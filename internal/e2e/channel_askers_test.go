package e2e_test

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/fuseone/agents/internal/admin"
	"github.com/fuseone/agents/internal/domain"
)

// admitsAnaAndBia stands in for the eligibility check, which the API wires; the binding,
// the directory, the consumer, the opener and both stores are the real ones.
type admitsAnaAndBia struct{}

func (admitsAnaAndBia) Ineligible(_ context.Context, _ pgx.Tx, _ admin.Conversation, ids []domain.UserID) ([]domain.UserID, error) {
	var bad []domain.UserID
	for _, id := range ids {
		if id != "usr_bia" && id != "usr_ana" {
			bad = append(bad, id)
		}
	}
	return bad, nil
}

/*
A conversation restricted to somebody else reopens only when its list is saved empty
(NT-026). Omitted keeps it; blanks, with or without a checker, are refused and keep it;
only [] opens it to anybody bound who holds run:trigger.
*/
func TestAsk_aRestrictedConversation_reopensOnlyWhenSavedEmpty(t *testing.T) {
	for _, name := range []string{"omitted", "blanks", "empty", "blank_without_checker"} {
		t.Run(name, func(t *testing.T) {
			c := aConversation(t)
			ctx := t.Context()
			c.channels.WithAskers(admitsAnaAndBia{})
			conv := admin.Conversation{ID: "C07", Label: "#cx", Enabled: true, Scope: domain.Scope{Company: "acme", Area: "cx"}, Askers: &[]domain.UserID{"usr_bia"}}
			save := func() error { return c.channels.PutConversation(ctx, "acme", conv, "usr_admin") }
			if err := save(); err != nil {
				t.Fatal(err)
			}
			ask := func(event, ts string) (string, string) {
				t.Helper()
				r := c.event(t, event, map[string]any{"type": "app_mention", "channel": "C07", "user": "U505", "text": "<@U0BOT> helper check queue", "ts": ts})
				if r.StatusCode != http.StatusOK {
					t.Fatal(r.Status)
				}
				if _, err := c.consumer.Sweep(ctx, time.Minute, 10); err != nil {
					t.Fatal(err)
				}
				var status, reason string
				if err := c.pool.QueryRow(ctx, "select status,reason from channel_inbox where event_id=$1", event).Scan(&status, &reason); err != nil {
					t.Fatal(err)
				}
				return status, reason
			}
			if status, why := ask("EvPrior", "1786.101"); status != "refused" || why != "not_an_asker" || c.runs(t) != 0 {
				t.Fatal("did not start from a restricted conversation")
			}
			switch name {
			case "omitted":
				conv.Askers = nil
			case "empty":
				conv.Askers = &[]domain.UserID{}
			case "blanks":
				conv.Askers = &[]domain.UserID{"", "  ", "\t"}
			case "blank_without_checker":
				conv.Askers = &[]domain.UserID{" "}
				c.channels.WithAskers(nil)
			}
			err := save()
			status, why := ask("EvAfter", "1786.102")
			if name == "empty" {
				if err != nil || status != "opened" || c.runs(t) != 1 {
					t.Error("[] should reopen the conversation")
				}
				return
			}
			if name == "omitted" && err != nil {
				t.Fatal(err)
			}
			if name != "omitted" && !admin.Invalid(err) {
				t.Errorf("expected invalid save, got %v", err)
			}
			if status != "refused" || why != "not_an_asker" || c.runs(t) != 0 {
				t.Error("askers was never explicitly empty, but the conversation reopened")
			}
		})
	}
}
