package admin_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/fuseone/agents/internal/admin"
	"github.com/fuseone/agents/internal/auth"
	"github.com/fuseone/agents/internal/domain"
	"github.com/fuseone/agents/internal/settings"
	"github.com/fuseone/agents/internal/spec"
	"github.com/fuseone/agents/internal/testdb"
	"github.com/jackc/pgx/v5/pgxpool"
)

/*
A save judging the people it adds needs no connection beyond its own (NT-026 review). The
check runs under the connection's lock; read through the pool, it waited for a connection
the queued saves held while they waited for its lock, and every one timed out once the
queue reached the pool's size.
*/
func TestPutConversation_savesQueuedOnTheLock_judgeTheirAskersWithoutAnotherConnection(t *testing.T) {
	for _, tc := range []struct {
		max   int32
		count int
	}{{3, 2}, {2, 2}, {4, 4}} {
		t.Run(fmt.Sprintf("%dc-%dw", tc.max, tc.count), func(t *testing.T) {
			observer := testdb.Isolated(t)
			cfg := observer.Config()
			cfg.MaxConns = tc.max
			cfg.MinConns = 0
			cfg.MinIdleConns = 0
			p, err := pgxpool.NewWithConfig(t.Context(), cfg)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(p.Close)
			store := settings.NewStore(p, testVault(t))
			slackConnection(t, store, "acme-slack")
			ch := admin.NewChannels(p, store, onlySlack{}).WithAskers(admin.NewAskerRule(auth.NewPostgres(p), spec.NewRegistry(p)))
			if _, err := p.Exec(t.Context(), `
                insert into principals (principal_id,kind,display) values ('usr_queued','user','Reviewer');
                insert into role_grants (principal_id,company_id,area_id,role) values ('usr_queued','acme','ops','author')
            `); err != nil {
				t.Fatal(err)
			}
			room := admin.Conversation{ID: "C-ASK", Scope: askersRoom, Enabled: true}
			if err := ch.PutConversation(t.Context(), "acme-slack", room, "usr_admin"); err != nil {
				t.Fatal(err)
			}
			gate := hold(t, observer, "channel:acme-slack")
			done := make([]chan error, tc.count)
			for i := range tc.count {
				timeout := 8 * time.Second
				r := room
				if i == 0 {
					timeout = 4 * time.Second
					r.Askers = &[]domain.UserID{"usr_queued"}
				}
				ctx, cancel := context.WithTimeout(t.Context(), timeout)
				defer cancel()
				done[i] = make(chan error, 1)
				go func() { done[i] <- ch.PutConversation(ctx, "acme-slack", r, "usr_admin") }()
				gate.waitFor(t, i+1)
			}
			gate.release(t)
			for i, result := range done {
				if err := <-result; err != nil {
					t.Errorf("writer %d: %v (canceled acquire count=%d)", i, err, p.Stat().CanceledAcquireCount())
				}
			}
		})
	}
}
