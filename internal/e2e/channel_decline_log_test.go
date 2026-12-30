package e2e_test

import (
	"bytes"
	"context"
	"log"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/fuseone/agents/internal/admin"
	"github.com/fuseone/agents/internal/auth"
	"github.com/fuseone/agents/internal/domain"
	"github.com/fuseone/agents/internal/httpapi"
	"github.com/fuseone/agents/internal/httpapi/openapi"
	"github.com/fuseone/agents/internal/ledger"
	"github.com/fuseone/agents/internal/spec"
)

/*
A stop's reason is free text an operator typed, and may carry personal data. A declined ask
keeps it out of the worker's log, the inbox's detail and the reply, in the asker's own area
and after the agent moved to another one (NT-026).

Serial on purpose: it swaps the default logger, which the conversation's consumer is built
with, and this package's parallel tests start only after the serial ones finish.
*/
func TestAsk_aDecline_logsNoneOfTheStopsFreeText(t *testing.T) {
	for _, tc := range []string{"paused", "draft", "stop_cx", "stop_finance", "watch_stop_finance"} {
		t.Run(tc, func(t *testing.T) {
			ctx := t.Context()
			var buf bytes.Buffer
			// SetDefault also points the standard logger at the new handler, and
			// restoring the slog default does not restore it.
			defer log.SetOutput(log.Writer())
			defer log.SetFlags(log.Flags())
			previous := slog.Default()
			slog.SetDefault(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelInfo})))
			defer slog.SetDefault(previous)
			c := aConversation(t)
			const marker = "ana.teste@example.invalid"
			state := spec.NewState(c.pool)
			switch tc {
			case "paused":
				if err := state.SetPaused(ctx, "helper", true, "usr_ana", time.Now()); err != nil {
					t.Fatal(err)
				}
			case "draft":
				if err := state.SetStage(ctx, "helper", domain.StageDraft, "usr_ana"); err != nil {
					t.Fatal(err)
				}
			default:
				area := "cx"
				if strings.HasSuffix(tc, "finance") {
					area = "finance"
					moved := false
					c.consumer.WithClock(func() time.Time {
						if !moved {
							moveHelperToFinance(t, c)
							moved = true
						}
						return time.Now()
					})
				}
				stopAreaFromTheAPI(t, c, area, "Follow up with "+marker)
			}
			if strings.HasPrefix(tc, "watch_") {
				watchedAlertFor(t, c, "EvReview")
			} else if r := c.mention(t, "EvReview", "<@U0BOT> helper check queue"); r.StatusCode != http.StatusOK {
				t.Fatal(r.Status)
			}
			if n, err := c.consumer.Sweep(ctx, time.Minute, 10); n != 0 || err != nil {
				t.Fatalf("sweep: %d %v", n, err)
			}
			if n, err := c.consumer.Answer(ctx, time.Minute, 10); n != 1 || err != nil || len(c.said.texts) != 1 {
				t.Fatalf("answer: %d %v", n, err)
			}
			status, _, detail := c.opened(t, "EvReview")
			var reason string
			var closed int
			if err := c.pool.QueryRow(ctx, "select reason from channel_inbox where event_id='EvReview'").Scan(&reason); err != nil {
				t.Fatal(err)
			}
			if err := c.pool.QueryRow(ctx, "select count(*) from idem_outcomes where outcome='closed'").Scan(&closed); err != nil {
				t.Fatal(err)
			}
			if status != "refused" || reason != "wont_start" || closed != 1 || c.runs(t) != 0 {
				t.Fatalf("status=%s reason=%s closed=%d runs=%d", status, reason, closed, c.runs(t))
			}
			if detail != "helper will not start now. Ask an administrator of its area." || c.said.texts[0] != detail {
				t.Fatalf("detail=%q, reply=%q", detail, c.said.texts[0])
			}
			if strings.Contains(buf.String(), marker) {
				t.Errorf("worker logged the operator's free text: %s", buf.String())
			}
		})
	}
}

func stopAreaFromTheAPI(t *testing.T, c *conversing, area, reason string) {
	t.Helper()
	scope := domain.Scope{Company: "acme", Area: domain.AreaID(area)}
	caller := domain.Principal{ID: "usr_admin", Kind: domain.PrincipalUser, Grants: []domain.Grant{{Scope: scope, Role: domain.RoleAdmin}}}
	ctx := auth.WithPrincipal(t.Context(), caller)
	api := httpapi.NewServer(ledger.NewPostgres(c.pool), "test").WithStops(admin.NewStops(c.pool))
	set := func(stopped bool) {
		r, err := api.SetStop(ctx, openapi.SetStopRequestObject{Body: &openapi.StopRequest{
			Level: "scope", Scope: &openapi.Scope{Company: "acme", Area: area}, Stopped: stopped, Reason: &reason,
		}})
		if _, ok := r.(openapi.SetStop204Response); !ok || err != nil {
			t.Fatalf("SetStop: %T %v", r, err)
		}
	}
	set(true)
	t.Cleanup(func() {
		err := admin.NewStops(c.pool).Start(context.Background(), domain.Stop{Level: domain.StopScope, Scope: scope, By: caller.ID})
		if err != nil {
			t.Error(err)
		}
	})
}
