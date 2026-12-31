package httpapi

import (
	"context"
	"errors"
	"fmt"

	"github.com/fuseone/agents/internal/channel"
	"github.com/fuseone/agents/internal/domain"
	"github.com/fuseone/agents/internal/httpapi/openapi"
	"github.com/fuseone/agents/internal/settings"
)

// errBindOutsideScope is a person bound on a company's or an area's connection
// who holds no grant inside it. Who they are is not said.
var errBindOutsideScope = errors.New("only a person holding a grant inside this connection's scope may be bound to it")

// conversationAuthority is where a conversation's doors are authorized
// (NT-019, phase 4 writers): an area's at the area, a company's at the
// company, a room for the whole installation at the installation, which is
// the platform's administration.
func conversationAuthority(scope domain.Scope) (settings.ScopeKind, domain.Scope) {
	switch {
	case scope.Company == domain.Installation:
		return settings.ScopeInstallation, domain.Scope{}
	case scope.Area != "":
		return settings.ScopeArea, scope
	default:
		return settings.ScopeCompany, scope
	}
}

// conversationConfigurer is configurerAt for a conversation of scope.
func (s *Server) conversationConfigurer(
	ctx context.Context, scope domain.Scope,
) (domain.UserID, *openapi.ForbiddenApplicationProblemPlusJSONResponse) {
	kind, stored := conversationAuthority(scope)
	return s.configurerAt(ctx, kind, stored)
}

/*
conversationWriter is the whole door to a conversation of scope: its configurer,
and for a room that hears the whole installation, the authority above every
company as well.

A room for the whole installation reads every company's runs into one place,
which is the disclosure the conversation scope exists to prevent, arriving as a
notification. Configuring channels is a curator's act and a curator granted on
one company holds it, so without the second check a company-level configurer
could build a room receiving another company's runs.

mayWriteConversation is the same door for a row already read.
*/
func (s *Server) conversationWriter(
	ctx context.Context, scope domain.Scope,
) (domain.UserID, *openapi.ForbiddenApplicationProblemPlusJSONResponse) {
	caller, resp := s.conversationConfigurer(ctx, scope)
	if resp != nil || !scope.IsInstallation() {
		return caller, resp
	}
	return s.governs(ctx)
}

// mayWriteConversation is conversationWriter for a principal in hand, as a
// listing judges each row it shows.
func mayWriteConversation(p domain.Principal, scope domain.Scope) bool {
	kind, stored := conversationAuthority(scope)
	if !mayConfigure(p, kind, stored) {
		return false
	}
	return !scope.IsInstallation() || p.Can(domain.PermCompanyWrite, domain.Scope{Company: domain.Installation})
}

/*
bindingAllowed judges a binding where its connection stands, under the
connection's lock (NT-019, phase 4 writers). On the installation's connection
binding stays the platform's, as before. On a company's or an area's, the
configurer there may bind, but only a person holding a grant inside that scope:
whoever owns the app can sign a click as any account bound to it, so the people
on it are kept to the people of its scope.

The person's grants are read here, before the write begins, and the judgement
made inside it reads nothing. Inside, the transaction already holds a connection
of the pool, and a directory read would ask for a second: with the pool spent by
writers doing the same, each waits for one another holds. Read before or inside,
it is the same answer: nothing a grant's change takes is held by the binding's
lock. A directory that cannot answer is an error, not a refusal.
*/
func (s *Server) bindingAllowed(
	ctx context.Context, principal domain.UserID, refused **openapi.ForbiddenApplicationProblemPlusJSONResponse,
) (func(settings.ScopeKind, domain.Scope) error, error) {
	held, err := s.grantsHeldBy(ctx, principal)
	if err != nil {
		return nil, err
	}
	return func(kind settings.ScopeKind, stored domain.Scope) error {
		if _, *refused = s.configurerAt(ctx, kind, stored); *refused != nil {
			return errMCPServerRefused
		}
		if kind == settings.ScopeInstallation {
			return nil
		}
		if !holdsInside(held, stored) {
			return errBindOutsideScope
		}
		return nil
	}, nil
}

// grantsHeldBy is where an enabled person holds grants. A grant over a scope, at
// its company, is not inside it: the caller judges that.
func (s *Server) grantsHeldBy(ctx context.Context, principal domain.UserID) ([]domain.Scope, error) {
	if s.people == nil {
		return nil, nil
	}
	found, err := s.people.People(ctx)
	if err != nil {
		return nil, fmt.Errorf("list people for a binding: %w", err)
	}
	for _, person := range found {
		if person.ID == string(principal) && !person.Disabled {
			return grantScopes(person), nil
		}
	}
	return nil, nil
}

func grantScopes(person domain.Person) []domain.Scope {
	scopes := make([]domain.Scope, 0, len(person.Grants))
	for _, grant := range person.Grants {
		scopes = append(scopes, grant.Scope)
	}
	return scopes
}

// holdsInside is whether any of these grants is inside scope. A grant over it, at its
// company, is not.
func holdsInside(held []domain.Scope, scope domain.Scope) bool {
	for _, one := range held {
		if scope.Contains(one) {
			return true
		}
	}
	return false
}

// connectionRefused is configurerAt as an allow, recording the refusal.
func (s *Server) connectionRefused(
	ctx context.Context, refused **openapi.ForbiddenApplicationProblemPlusJSONResponse,
) func(settings.ScopeKind, domain.Scope) error {
	return func(kind settings.ScopeKind, stored domain.Scope) error {
		if _, *refused = s.configurerAt(ctx, kind, stored); *refused != nil {
			return errMCPServerRefused
		}
		return nil
	}
}

// errRoomOutsideConnection is a room whose connection, as the post read it,
// does not carry the room's scope.
var errRoomOutsideConnection = errors.New("the conversation is outside the scope of the connection it names")

// carriesRoom is the allow a test post opens its connection with: the
// connection's scope must contain the room's, judged on the row it posts
// through.
func carriesRoom(room domain.Scope) func(settings.ScopeKind, domain.Scope) error {
	return func(kind settings.ScopeKind, stored domain.Scope) error {
		serves, known := channel.ConnectionScope(kind, stored)
		if !known || !serves.Contains(room) {
			return errRoomOutsideConnection
		}
		return nil
	}
}
