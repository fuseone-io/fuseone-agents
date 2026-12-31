package main

import (
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/fuseone/agents/internal/admin"
	"github.com/fuseone/agents/internal/httpapi"
	"github.com/fuseone/agents/internal/settings"
)

// conversationDrivers is the driver table as conversations use it: the kinds
// a connection may be written for, and the post that proves one.
type conversationDrivers interface {
	admin.Drivers
	httpapi.Announcer
}

// withConversations wires channel administration. serve calls it, and so do
// the journey tests, so the wiring the tests walk is the one that ships.
func withConversations(
	api *httpapi.Server, pool *pgxpool.Pool, store *settings.Store, drivers conversationDrivers,
) (*httpapi.Server, *admin.Channels) {
	channels := admin.NewChannels(pool, store, drivers)
	return api.WithChannels(channels, drivers), channels
}
