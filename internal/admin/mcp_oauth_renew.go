package admin

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/fuseone/agents/internal/domain"
)

/*
One renewal of a stored grant at a time, across every worker.

A provider that rotates refresh tokens spends the old one on each renewal, and
one that detects reuse may end the whole session when the spent one comes
back. Two workers renewing the same grant at once, as both do right after a
deploy, is exactly that. A renewal therefore holds the grant's row, reads what
is stored now, and asks the provider only while that is still spent; the
worker that waited takes the grant the other one stored. The provider is asked
with the row held, so the wait is bounded by the renewal's own timeout.
*/

// MCPOAuthRenewal is one renewal of the grant the worker connected with: the
// server's when Principal is empty, else that person's.
type MCPOAuthRenewal struct {
	Server    string
	Scope     domain.Scope
	Principal domain.UserID
	// Spent says whether a grant has to be renewed before it is used.
	Spent func(domain.MCPOAuthGrant) bool
	// Renew asks the provider for a grant from the one stored now. It is
	// called with the row held, and only when that grant is spent.
	Renew func(ctx context.Context, current domain.MCPOAuthGrant) (domain.MCPOAuthGrant, error)
}

// UnsavedRenewalError is a renewal the provider answered and the store did
// not record. The provider may have spent the refresh token Was held, so the
// caller keeps Next and writes it again before using it.
type UnsavedRenewalError struct {
	Was, Next domain.MCPOAuthGrant
	Err       error
}

func (e *UnsavedRenewalError) Error() string {
	return fmt.Sprintf("admin: the renewed grant was not stored: %v", e.Err)
}

func (e *UnsavedRenewalError) Unwrap() error { return e.Err }

// errTaken stops the write when the grant stored now is not spent: another
// worker renewed it, and it is used as it is.
var errTaken = errors.New("admin: the stored grant is not spent")

// RenewMCPOAuth answers a grant that is not spent: the one stored now when
// another worker renewed it meanwhile, else the provider's renewal of it,
// stored in the same transaction that held the row.
func (i *Integrations) RenewMCPOAuth(ctx context.Context, r MCPOAuthRenewal) (domain.MCPOAuthGrant, error) {
	if strings.TrimSpace(r.Server) == "" {
		return domain.MCPOAuthGrant{}, ErrNoName
	}
	if r.Spent == nil || r.Renew == nil {
		return domain.MCPOAuthGrant{}, errors.New("admin: a renewal says when a grant is spent and how to renew it")
	}
	var taken, tried, was, renewed domain.MCPOAuthGrant
	resolve := func(current domain.MCPOAuthGrant) (domain.MCPOAuthGrant, error) {
		if !r.Spent(current) {
			taken = current
			return domain.MCPOAuthGrant{}, errTaken
		}
		tried = current
		next, err := r.Renew(ctx, current)
		if err != nil {
			return domain.MCPOAuthGrant{}, err
		}
		if next.Empty() {
			return domain.MCPOAuthGrant{}, errors.New("admin: the provider's renewal holds no grant")
		}
		was, renewed = current, next
		return next, nil
	}
	refresh := MCPOAuthRefresh{Server: r.Server, Scope: r.Scope, Principal: r.Principal}
	var err error
	if r.Principal != "" {
		err = i.refreshMCPPersonalOAuth(ctx, refresh, resolve)
	} else {
		err = i.refreshServerOAuth(ctx, refresh, resolve)
	}
	switch {
	case err == nil:
		return renewed, nil
	case errors.Is(err, errTaken):
		return taken, nil
	case !renewed.Empty():
		return domain.MCPOAuthGrant{}, &UnsavedRenewalError{Was: was, Next: renewed, Err: err}
	case errors.Is(err, ErrGrantRefused) && r.Principal != "":
		// The person's grant is over: marked so nobody keeps asking the
		// provider with it. The refusal is what the caller hears either way.
		if mark := i.markPersonalRefused(ctx, r, tried); mark != nil && !errors.Is(mark, ErrOAuthGrantChanged) {
			return domain.MCPOAuthGrant{}, errors.Join(err, mark)
		}
	}
	return domain.MCPOAuthGrant{}, err
}
