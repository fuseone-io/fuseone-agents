package e2e_test

import (
	"context"
	"fmt"
	"github.com/fuseone/agents/internal/admin"
	"github.com/fuseone/agents/internal/auth"
	"github.com/fuseone/agents/internal/channel/connect"
	"github.com/fuseone/agents/internal/domain"
	"github.com/fuseone/agents/internal/settings"
	"github.com/fuseone/agents/internal/spec"
	"github.com/fuseone/agents/internal/vault"
	"github.com/jackc/pgx/v5/pgxpool"
	"slices"
	"testing"
	"time"
)

func channelsOnAPoolOf(t *testing.T, c *conversing, n int32) (*pgxpool.Pool, *admin.Channels, *admin.AskerRule) {
	t.Helper()
	cfg := c.pool.Config()
	cfg.MaxConns = n
	cfg.MinConns = 0
	cfg.MinIdleConns = 0
	pool, err := pgxpool.NewWithConfig(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	v, err := vault.New(make([]byte, 32), "test")
	if err != nil {
		t.Fatal(err)
	}
	store := settings.NewStore(pool, v)
	rule := admin.NewAskerRule(auth.NewPostgres(pool), spec.NewRegistry(pool))
	return pool, admin.NewChannels(pool, store, connect.New(store)).WithAskers(rule), rule
}

func cxRoom(agent domain.AgentID) admin.Conversation {
	return admin.Conversation{ID: "C07", Scope: domain.Scope{Company: "acme", Area: "cx"}, Agent: agent, Enabled: true}
}

// A save adding an asker on a pool of one connection: the check reads inside the save's own
// transaction, with or without a named agent, so there is nothing else to wait for.
func TestPutConversation_onAPoolOfOne_judgesItsAskersInsideItsOwnTransaction(t *testing.T) {
	c := aConversation(t)
	for _, n := range []int32{1, 2} {
		for _, agent := range []domain.AgentID{"", "helper"} {
			t.Run(fmt.Sprintf("pool%d-agent-%s", n, agent), func(t *testing.T) {
				pool, ch, rule := channelsOnAPoolOf(t, c, n)
				room := cxRoom(agent)
				room.Askers = &[]domain.UserID{}
				ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
				defer cancel()
				if err := ch.PutConversation(ctx, "acme", room, "usr_admin"); err != nil {
					t.Fatalf("control, empty: %v", err)
				}
				elig, err := rule.Eligible(ctx, room)
				if err != nil || !slices.ContainsFunc(elig, func(e auth.Eligible) bool { return e.ID == "usr_ana" }) {
					t.Fatalf("control, eligible=%v err=%v", elig, err)
				}
				count := pool.Stat().CanceledAcquireCount()
				room.Askers = &[]domain.UserID{"usr_ana"}
				err = ch.PutConversation(ctx, "acme", room, "usr_admin")
				if err != nil {
					t.Errorf("valid addition: %v; pool canceled acquires=+%d", err, pool.Stat().CanceledAcquireCount()-count)
				}
			})
		}
	}
}
