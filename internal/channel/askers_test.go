package channel_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/fuseone/agents/internal/channel"
	"github.com/fuseone/agents/internal/domain"
	"github.com/fuseone/agents/internal/settings"
)

/*
NT-026: a conversation may name who may ask in it. The list restricts and never grants: a
person on it still needs a binding and run:trigger in the agent's scope, and a person off it
is refused even with both. An empty list is today's rule.
*/

// The list comes back from the same read as the scope, the agent and the mode. Read
// apart, an edit landing between the reads would govern one ask by two configurations.
func TestResolve_aConversationNamingItsAskers_answersThemFromTheSameRow(t *testing.T) {
	store, _, settingsStore := configuredChannelsWithStore(t)
	if err := settingsStore.Put(t.Context(), settings.Setting{
		ScopeKind: settings.ScopeArea, Scope: ops,
		Kind:    channel.KindConversation,
		Name:    channel.ConversationKey("acme-slack", "C-ASK"),
		Value:   []byte(`{"channel":"acme-slack","keyVersion":2,"mode":"mentions","agent":"triagem","askers":["usr_ana","usr_bia"]}`),
		Enabled: true, UpdatedBy: "usr_admin",
	}); err != nil {
		t.Fatalf("write the row: %v", err)
	}
	got, err := store.Resolve(t.Context(), installed("acme-slack"), "C-ASK")
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if !slices.Equal(got.Askers, []domain.UserID{"usr_ana", "usr_bia"}) || got.Agent != "triagem" {
		t.Errorf("Resolve = %+v, want the askers beside the agent", got)
	}
}

func TestSweep_aPersonOffAFilledList_isRefusedAsNotAnAsker(t *testing.T) {
	c, parts := consumerWith(t, "<@U07BOT> triagem algo", func(p *consumerParts) {
		p.scopes.askers = []domain.UserID{"usr_bia"}
	})
	sweepAndAnswer(t, c)
	if parts.opener.calls != 0 {
		t.Fatal("a run opened for a person off the conversation's list")
	}
	if got := settledOf(t, parts.arrival.EventID); got.status != "refused" || got.reason != "not_an_asker" {
		t.Errorf("settled %+v, want refused as not_an_asker", got)
	}
	if len(parts.answers.said) != 1 || !strings.Contains(parts.answers.said[0], "only from the people its administrators chose") {
		t.Errorf("said = %v, want the list's rule said", parts.answers.said)
	}
	// The reply names neither the list nor anybody on it.
	if strings.Contains(parts.answers.said[0], "usr_bia") {
		t.Errorf("said %q, which names somebody on the list", parts.answers.said[0])
	}
}

func TestSweep_aPersonOnAFilledList_starts(t *testing.T) {
	c, parts := consumerWith(t, "<@U07BOT> triagem algo", func(p *consumerParts) {
		p.scopes.askers = []domain.UserID{"usr_bia", "usr_ana"}
	})
	sweepAndAnswer(t, c)
	if parts.opener.calls != 1 {
		t.Errorf("opened %d runs, want the listed person's one", parts.opener.calls)
	}
}

// The list restricts and never grants: run:trigger is asked first, and its refusal is the
// one the person reads.
func TestSweep_aListedPersonWithoutRunTrigger_isRefusedAsWithoutIt(t *testing.T) {
	c, parts := consumerWith(t, "<@U07BOT> triagem algo", func(p *consumerParts) {
		p.scopes.askers = []domain.UserID{"usr_ana"}
		p.asker = askerHolding(domain.RoleApprover, ops)
	})
	sweepAndAnswer(t, c)
	if got := settledOf(t, parts.arrival.EventID); got.reason != "no_run_trigger" {
		t.Errorf("settled %+v, want refused as no_run_trigger", got)
	}
}

// A list whose every entry admits nobody — disabled, removed — is a conversation nobody may
// ask from, never one anybody may. It is not empty.
func TestSweep_aListWhoseOnlyEntryWasDisabled_admitsNobody(t *testing.T) {
	c, parts := consumerWith(t, "<@U07BOT> triagem algo", func(p *consumerParts) {
		p.scopes.askers = []domain.UserID{"usr_gone"}
	})
	sweepAndAnswer(t, c)
	if got := settledOf(t, parts.arrival.EventID); got.reason != "not_an_asker" {
		t.Errorf("settled %+v, want refused as not_an_asker", got)
	}
}

// A watched message runs as its configured principal; the list is about mentions.
func TestSweep_aWatchedMessage_startsWhateverTheListHolds(t *testing.T) {
	c, parts := consumerWith(t, "firing alertGatewayRTMInterfaceErrors", func(p *consumerParts) {
		p.scopes.askers = []domain.UserID{"usr_bia"}
		p.arrival.Agent, p.arrival.RunAs = "triagem", "usr_opsbot"
		p.arrival.AskedBy, p.arrival.Source = "bot:B-alerts", channel.Source{Bot: "B-alerts"}
	})
	sweepAndAnswer(t, c)
	if parts.opener.calls != 1 {
		t.Errorf("opened %d runs, want the watched message's", parts.opener.calls)
	}
}

// Off the list and without the permission: the permission is asked first (NT-026 order),
// so the person is told what they lack rather than that the room chose others.
func TestSweep_aPersonOffTheListWithoutRunTrigger_isToldTheyLackIt(t *testing.T) {
	c, parts := consumerWith(t, "<@U07BOT> triagem algo", func(p *consumerParts) {
		p.scopes.askers = []domain.UserID{"usr_bia"}
		p.asker = askerHolding(domain.RoleApprover, ops)
	})
	sweepAndAnswer(t, c)
	if got := settledOf(t, parts.arrival.EventID); got.reason != "no_run_trigger" {
		t.Errorf("settled %+v, want refused as no_run_trigger", got)
	}
}

// Empty is today's rule with the permission check: anybody bound who holds run:trigger.
func TestSweep_anEmptyList_admitsAnyBoundPersonHoldingRunTrigger(t *testing.T) {
	c, parts := consumerWith(t, "<@U07BOT> triagem algo", func(p *consumerParts) {
		p.scopes.askers = []domain.UserID{}
	})
	sweepAndAnswer(t, c)
	if parts.opener.calls != 1 {
		t.Errorf("opened %d runs, want one for a bound person holding run:trigger", parts.opener.calls)
	}
}
