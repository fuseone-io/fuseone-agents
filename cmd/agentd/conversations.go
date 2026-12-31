package main

import (
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/fuseone/agents/internal/admin"
	"github.com/fuseone/agents/internal/auth"
	"github.com/fuseone/agents/internal/httpapi"
	"github.com/fuseone/agents/internal/settings"
	"github.com/fuseone/agents/internal/spec"
)

// conversationDrivers is the driver table as conversations use it: the kinds
// a connection may be written for, and the post that proves one.
type conversationDrivers interface {
	admin.Drivers
	httpapi.Announcer
}

// withConversations wires channel administration and who may ask in a
// conversation (NT-026). One rule judges the save and answers the picker, so
// the picker offers exactly who the save accepts. serve calls it, and so does
// the journey test, so the wiring the test walks is the one that ships.
func withConversations(
	api *httpapi.Server, pool *pgxpool.Pool, store *settings.Store, drivers conversationDrivers,
) (*httpapi.Server, *admin.Channels) {
	askers := admin.NewAskerRule(auth.NewPostgres(pool), spec.NewRegistry(pool))
	channels := admin.NewChannels(pool, store, drivers).WithAskers(askers)
	return api.WithChannels(channels, drivers).WithEligibleAskers(askers), channels
}
