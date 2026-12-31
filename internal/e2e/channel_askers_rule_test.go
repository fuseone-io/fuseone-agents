package e2e_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/fuseone/agents/internal/admin"
	"github.com/fuseone/agents/internal/auth"
	"github.com/fuseone/agents/internal/domain"
	"github.com/fuseone/agents/internal/spec"
)

/*
A company's conversation with no agent of its own (NT-026). Ana is an Author in CX only. She
is eligible to be named, because she may start an agent the conversation reaches; once named
she starts CX's agent and is refused Finance's with no_run_trigger. Somebody the directory
does not know is not eligible. The rule, the directory and the catalogue are the real ones.
*/
func TestAsk_aCompanyConversation_namesAnAreaAuthorWhoStartsOnlyTheirArea(t *testing.T) {
	ctx := t.Context()
	c := aConversation(t)
	mapToTheCompany(t, c)
	publishBillingInFinance(t, c)
	c.channels.WithAskers(admin.NewAskerRule(auth.NewPostgres(c.pool), c.registry))

	room := func(askers ...domain.UserID) admin.Conversation {
		return admin.Conversation{
			ID: "C07", Label: "#acme", Enabled: true, Scope: domain.Scope{Company: "acme"}, Askers: &askers,
		}
	}
	if err := c.channels.PutConversation(ctx, "acme", room("usr_ana"), "usr_admin"); err != nil {
		t.Fatalf("name Ana: %v", err)
	}
	if err := c.channels.PutConversation(ctx, "acme", room("usr_ana", "usr_eve"), "usr_admin"); !errors.Is(err, admin.ErrIneligibleAsker) {
		t.Fatalf("name somebody unknown = %v, want ErrIneligibleAsker", err)
	}

	for event, want := range map[string]string{
		"EvHelper":  "",
		"EvBilling": "no_run_trigger",
	} {
		agent := strings.ToLower(strings.TrimPrefix(event, "Ev"))
		c.mention(t, event, "<@U0BOT> "+agent+" look at the queue")
		if _, err := c.consumer.Sweep(ctx, time.Minute, 10); err != nil {
			t.Fatalf("sweep %s: %v", event, err)
		}
		var status, reason string
		if err := c.pool.QueryRow(ctx,
			`select status, reason from channel_inbox where event_id = $1`, event).Scan(&status, &reason); err != nil {
			t.Fatalf("read %s: %v", event, err)
		}
		if reason != want || (want == "" && status != "opened") {
			t.Errorf("%s settled %s as %q, want %q", event, status, reason, want)
		}
	}
}

func publishBillingInFinance(t *testing.T, c *conversing) {
	t.Helper()
	ctx := t.Context()
	text := strings.NewReplacer("id: helper", "id: billing", "name: Helper", "name: Billing", "area: cx", "area: finance").Replace(askable)
	s, err := spec.Parse("billing.agent.md", []byte(text))
	if err != nil {
		t.Fatal(err)
	}
	if err := c.registry.Publish(ctx, s, "usr_admin", "acme"); err != nil {
		t.Fatalf("publish billing: %v", err)
	}
	state := spec.NewState(c.pool)
	if err := state.SetStage(ctx, "billing", domain.StageCopilot, "usr_admin"); err != nil {
		t.Fatal(err)
	}
	if err := state.SetPaused(ctx, "billing", false, "usr_admin", time.Now()); err != nil {
		t.Fatal(err)
	}
}
