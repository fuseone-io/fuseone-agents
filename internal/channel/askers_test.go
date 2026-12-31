package channel_test

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/fuseone/agents/internal/auth"
	"github.com/fuseone/agents/internal/channel"
	"github.com/fuseone/agents/internal/domain"
	"github.com/fuseone/agents/internal/settings"
)

/*
NT-026: a conversation may name who may ask in it. The list restricts and never grants: a
person on it still needs a binding to an enabled person, and a person off it is refused
even with one. An empty list is today's rule.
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

// The list restricts and never grants: an account a run may not act for is refused for
// that, listed or not, and is told so.
func TestSweep_aListedAccountARunMayNotActFor_isRefusedAsDisabled(t *testing.T) {
	c, parts := consumerWith(t, "<@U07BOT> triagem algo", func(p *consumerParts) {
		p.scopes.askers = []domain.UserID{"usr_ana"}
		p.askerErr = auth.ErrBadCredential
	})
	sweepAndAnswer(t, c)
	if got := settledOf(t, parts.arrival.EventID); got.reason != "account_disabled" {
		t.Errorf("settled %+v, want refused as account_disabled", got)
	}
}

// A listed person needs no role where the agent lives.
func TestSweep_aListedPersonHoldingOnlyApprover_starts(t *testing.T) {
	c, parts := consumerWith(t, "<@U07BOT> triagem algo", func(p *consumerParts) {
		p.scopes.askers = []domain.UserID{"usr_ana"}
		p.asker = askerHolding(domain.RoleApprover, ops)
	})
	sweepAndAnswer(t, c)
	if parts.opener.calls != 1 {
		t.Errorf("opened %d runs, want the listed person's one", parts.opener.calls)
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

// The person an open conversation admits with no role at all is refused once a filled list
// leaves them out.
func TestSweep_aPersonWithNoRoleOffAFilledList_isRefusedAsNotAnAsker(t *testing.T) {
	c, parts := consumerWith(t, "<@U07BOT> triagem algo", func(p *consumerParts) {
		p.scopes.askers = []domain.UserID{"usr_bia"}
		p.asker = domain.Principal{Kind: domain.PrincipalUser}
	})
	sweepAndAnswer(t, c)
	if got := settledOf(t, parts.arrival.EventID); got.reason != "not_an_asker" {
		t.Errorf("settled %+v, want refused as not_an_asker", got)
	}
}

// Empty is today's rule: anybody bound who is an enabled person, whatever they hold.
func TestSweep_anEmptyList_admitsAnyBoundEnabledPerson(t *testing.T) {
	c, parts := consumerWith(t, "<@U07BOT> triagem algo", func(p *consumerParts) {
		p.scopes.askers = []domain.UserID{}
		p.asker = domain.Principal{Kind: domain.PrincipalUser}
	})
	sweepAndAnswer(t, c)
	if parts.opener.calls != 1 {
		t.Errorf("opened %d runs, want one for a bound, enabled person", parts.opener.calls)
	}
}

/*
The account is asked before the list (NT-026, Revision 1), and the order is what keeps two
answers right for a person the list leaves out: a disabled account is told it is disabled,
and a directory that could not be read leaves the ask pending. Read the other way, both
would be settled as not_an_asker, and an infrastructure failure would close the ask for good.
*/
func TestSweep_offAFilledList_theAccountIsJudgedBeforeTheList(t *testing.T) {
	for _, tc := range []struct {
		name           string
		lookup         error
		status, reason string
	}{
		{"a disabled account", auth.ErrBadCredential, "refused", "account_disabled"},
		{"a directory that could not be read", errors.New("the directory is away"), "pending", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, parts := consumerWith(t, "<@U07BOT> triagem algo", func(p *consumerParts) {
				p.scopes.askers = []domain.UserID{"usr_bia"}
				p.askerErr = tc.lookup
			})
			opened, err := c.Sweep(t.Context(), time.Minute, 10)
			if (err != nil) != (tc.status == "pending") {
				t.Errorf("Sweep error = %v, want one only while the ask waits", err)
			}
			got := settledOf(t, parts.arrival.EventID)
			if got.status != tc.status || got.reason != tc.reason || opened != 0 || parts.opener.calls != 0 {
				t.Errorf("settled %+v, opened %d; want %s/%q and nothing opened", got, opened, tc.status, tc.reason)
			}
		})
	}
}
