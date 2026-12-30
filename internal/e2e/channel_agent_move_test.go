package e2e_test

import (
	"strings"
	"testing"
	"time"

	"github.com/fuseone/agents/internal/admin"
	"github.com/fuseone/agents/internal/auth"
	"github.com/fuseone/agents/internal/domain"
	"github.com/fuseone/agents/internal/engine"
	"github.com/fuseone/agents/internal/ledger"
	"github.com/fuseone/agents/internal/spec"
)

/*
A mention opens a run only in the scope its permission was judged in (NT-026).

The person is an Author in CX only. The agent's current version moves to Finance before the
mention, or between the consumer judging the permission and the opener pinning the version,
in an area conversation and in a company one. Whatever the order, no run opens in Finance on
their behalf.
*/
func TestAsk_anAgentMovedToAnotherArea_neverOpensWherePermissionWasNotJudged(t *testing.T) {
	for _, when := range []string{"area_before_mention", "area_during_open", "company_during_open"} {
		t.Run(when, func(t *testing.T) {
			ctx := t.Context()
			c := aConversation(t)
			if when == "company_during_open" {
				mapToTheCompany(t, c)
			}
			who, err := auth.NewPostgres(c.pool).PrincipalByID(ctx, "usr_ana")
			if err != nil {
				t.Fatal(err)
			}
			if when == "area_before_mention" {
				moveHelperToFinance(t, c)
			} else {
				// The ceiling reads its clock after the permission is judged and before the
				// opener pins the version: the move lands in that window.
				moved := false
				c.consumer.WithClock(func() time.Time {
					if !moved {
						moveHelperToFinance(t, c)
						moved = true
					}
					return time.Now()
				})
			}
			if r := c.mention(t, "EvMove", "<@U0BOT> helper look at the queue"); r.StatusCode != 200 {
				t.Fatal(r.Status)
			}
			if _, err := c.consumer.Sweep(ctx, time.Minute, 10); err != nil {
				t.Fatalf("sweep: %v", err)
			}
			status, id, _ := c.opened(t, "EvMove")
			if status != "opened" {
				if c.runs(t) != 0 {
					t.Fatalf("a run exists while the ask is %s", status)
				}
				return
			}
			steps, err := ledger.NewPostgres(c.pool).Read(ctx, domain.RunID(id), 0)
			if err != nil || len(steps) == 0 {
				t.Fatalf("read the opening: %v", err)
			}
			if first := steps[0]; !who.Can(domain.PermRunTrigger, first.Scope) {
				t.Fatalf("run_started in %s for %s without run:trigger there", first.Scope, first.OnBehalfOf)
			}
			if when == "area_before_mention" {
				t.Fatal("a withdrawn version started after helper left CX")
			}
		})
	}
}

func mapToTheCompany(t *testing.T, c *conversing) {
	t.Helper()
	room := admin.ConversationRef{Channel: "acme", ID: "C07", Scope: domain.Scope{Company: "acme", Area: "cx"}}
	if err := c.channels.DeleteConversation(t.Context(), room, "usr_admin"); err != nil {
		t.Fatal(err)
	}
	if err := c.channels.PutConversation(t.Context(), room.Channel, admin.Conversation{
		ID: room.ID, Label: "#acme", Enabled: true, Scope: domain.Scope{Company: "acme"},
	}, "usr_admin"); err != nil {
		t.Fatal(err)
	}
}

func moveHelperToFinance(t *testing.T, c *conversing) {
	t.Helper()
	ctx := t.Context()
	if c.runs(t) != 0 {
		t.Fatal("a run opened before the move")
	}
	moved, err := spec.Parse("helper.agent.md", []byte(strings.Replace(askable, "area: cx", "area: finance", 1)))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := spec.NewPublisher(c.pool, engine.SystemClock{}).Publish(ctx, spec.Publication{
		Spec: moved, By: "usr_admin", Company: "acme",
	}); err != nil {
		t.Fatal(err)
	}
	current, err := c.registry.Versions(ctx, "helper")
	if err != nil || len(current) == 0 || current[0].VersionID != moved.Version {
		t.Fatalf("helper did not move: %v", err)
	}
}
