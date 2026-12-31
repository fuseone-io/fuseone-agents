package admin

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/fuseone/agents/internal/channel"
	"github.com/fuseone/agents/internal/domain"
	"github.com/fuseone/agents/internal/settings"
)

// ErrConversationOutsideConnection is a connection or a conversation that
// would leave a conversation on a connection whose scope does not contain it.
var ErrConversationOutsideConnection = errors.New(
	"admin: a conversation is outside the scope of the connection it names")

/*
connectionStoredAt is where a connection write lands (NT-019, phase 4 writers): the
scope its writer named, the installation when none was named, as every write
was before areas had their own. A scope no reader knows is refused before
anything is written, since every reader would refuse the row.
*/
func connectionStoredAt(kind settings.ScopeKind, stored domain.Scope) (settings.ScopeKind, domain.Scope, domain.Scope, error) {
	if kind == "" {
		kind = settings.ScopeInstallation
	}
	serves, known := channel.ConnectionScope(kind, stored)
	if !known {
		return "", domain.Scope{}, domain.Scope{}, fmt.Errorf("%w: %s %s", channel.ErrConnectionScopeUnknown, kind, stored)
	}
	return kind, stored, serves, nil
}

// trailScope is the scope a connection's acts are recorded at: the
// installation's as before, an area's or a company's own.
func trailScope(kind settings.ScopeKind, stored domain.Scope) domain.Scope {
	if kind == settings.ScopeInstallation {
		return domain.Scope{}
	}
	return stored
}

// refuseConversationsOutside stops a connection being stored where it would
// carry nothing for a conversation already attached to its name. Read under
// the connection's lock, which every conversation write takes too.
func (c *Channels) refuseConversationsOutside(
	ctx context.Context, conn settings.DB, name string, serves domain.Scope,
) error {
	stored, err := c.settings.ListByChannelTx(ctx, conn, channel.KindConversation, name)
	if err != nil {
		return fmt.Errorf("admin: read conversations of %s: %w", name, err)
	}
	for _, conv := range conversationsOf(name, stored) {
		if !serves.Contains(conv.Scope) {
			return fmt.Errorf("%w: %s", ErrConversationOutsideConnection, conv.ID)
		}
	}
	return nil
}

// channelStoredAtOn is where a connection's row lives, read on db. found is
// false for a name no row holds.
func channelStoredAtOn(
	ctx context.Context, db settings.DB, name string,
) (kind settings.ScopeKind, stored domain.Scope, found bool, err error) {
	var k, company, area string
	err = db.QueryRow(ctx, `
		select scope_kind, company_id, area_id from settings
		where kind = $1 and name = $2`, string(channel.KindChannel), name,
	).Scan(&k, &company, &area)
	if errors.Is(err, pgx.ErrNoRows) {
		return settings.ScopeInstallation, domain.Scope{}, false, nil
	}
	if err != nil {
		return "", domain.Scope{}, false, fmt.Errorf("admin: find channel %s: %w", name, err)
	}
	return settings.ScopeKind(k), domain.Scope{Company: domain.CompanyID(company), Area: domain.AreaID(area)}, true, nil
}

// refuseOutsideConnection stops a conversation naming a connection whose scope
// does not contain its own (NT-019): acme/cx's conversation may use the
// platform's connection or acme/cx's own, never acme/finance's. Read under the
// connection's lock. A connection not stored yet is not a refusal: a
// conversation may be configured before its connection, and that connection
// is then refused a scope that would strand it.
func refuseOutsideConnection(ctx context.Context, conn settings.DB, name string, scope domain.Scope) error {
	kind, stored, found, err := channelStoredAtOn(ctx, conn, name)
	if err != nil || !found {
		return err
	}
	serves, known := channel.ConnectionScope(kind, stored)
	if !known || !serves.Contains(scope) {
		return fmt.Errorf("%w: %s", ErrConversationOutsideConnection, name)
	}
	return nil
}

// connectionAllowed reads where a connection stands under its lock, which the
// caller holds, and asks allow there: a connection that does not exist is
// ErrNoConnection, and one of no known scope is not anybody's to act on.
func connectionAllowed(
	ctx context.Context, conn settings.DB, name string, allow func(settings.ScopeKind, domain.Scope) error,
) error {
	kind, stored, found, err := channelStoredAtOn(ctx, conn, name)
	if err != nil {
		return err
	}
	if _, known := channel.ConnectionScope(kind, stored); !found || !known {
		return fmt.Errorf("%w: %s", ErrNoConnection, name)
	}
	if allow == nil {
		return nil
	}
	return allow(kind, stored)
}

// CheckConversationScope refuses a scope no conversation can be written for: no
// company, or the installation with an area. The save asks it, and so does
// anything that answers about a conversation before one is saved, so neither
// reads the directory for a scope the save would refuse.
func CheckConversationScope(scope domain.Scope) error {
	if scope.Company == "" {
		return ErrNoCompany
	}
	if scope.Company == domain.Installation && !scope.IsInstallation() {
		return ErrInstallationArea
	}
	return nil
}
