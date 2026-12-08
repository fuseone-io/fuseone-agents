package main

import (
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/fuseone/agents/internal/admin"
	"github.com/fuseone/agents/internal/auth"
	"github.com/fuseone/agents/internal/httpapi"
	"github.com/fuseone/agents/internal/ledger"
	"github.com/fuseone/agents/internal/settings"
)

/*
socketDecisions is what a press over Socket Mode decides with: the HTTP door's
own decision, over the same ledger, the same content store and the same
directory, so the worker holds no approval path of its own. The connection's
door answers who an account speaks for and can configure nothing.
*/
func socketDecisions(store Store, pool *pgxpool.Pool, conf *settings.Store) *httpapi.ChannelHooks {
	return httpapi.NewChannelHooks(
		ledgerAPI(store, version).WithContent(ledger.NewContent(pool)),
		admin.NewChannelDoor(pool, conf), auth.NewPostgres(pool),
		time.Now, slog.Default())
}
