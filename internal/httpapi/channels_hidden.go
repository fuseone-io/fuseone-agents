package httpapi

import (
	"context"
	"errors"

	"github.com/fuseone/agents/internal/admin"
	"github.com/fuseone/agents/internal/auth"
	"github.com/fuseone/agents/internal/domain"
	"github.com/fuseone/agents/internal/settings"
)

/*
A connection the listing does not show the caller is, to the caller, one that does not
exist. The doors that name a connection answer them so, word for word: a refusal naming
the permission and the scope it was asked in would say that the connection exists and
whose it is, which the listing keeps from them (NT-019, rule 4).
*/

// errConnectionHidden is a connection the caller is not shown.
var errConnectionHidden = errors.New("no such connection for this caller")

// unlessHidden judges first whether the caller is shown the connection, and then allow.
func unlessHidden(ctx context.Context, allow func(settings.ScopeKind, domain.Scope) error) func(settings.ScopeKind, domain.Scope) error {
	p, _ := auth.PrincipalFrom(ctx)
	return func(kind settings.ScopeKind, stored domain.Scope) error {
		if listed, _ := rowListing(p, kind, stored); !listed {
			return errConnectionHidden
		}
		return allow(kind, stored)
	}
}

// answeredAsAbsent is an error the caller is told as a connection that does not exist.
func answeredAsAbsent(err error) bool {
	return errors.Is(err, errConnectionHidden) || errors.Is(err, admin.ErrNoConnection) ||
		errors.Is(err, admin.ErrChannelUnknown)
}

// goneForThePlatform is a removal on a connection that no longer exists, asked by
// whoever has authority over a name no row holds: the installation's. Nothing is left to
// remove, and that is done.
func goneForThePlatform(ctx context.Context, err error) bool {
	p, _ := auth.PrincipalFrom(ctx)
	return errors.Is(err, admin.ErrNoConnection) && mayConfigure(p, settings.ScopeInstallation, domain.Scope{})
}
