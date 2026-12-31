package channel_test

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/fuseone/agents/internal/auth"
	"github.com/fuseone/agents/internal/channel"
	"github.com/fuseone/agents/internal/domain"
	"github.com/fuseone/agents/internal/trigger"
)

/*
NT-026, Revision 1: a binding admits, read against the directory at the moment of the ask.
The person must be somebody a run may act for: enabled, and a person rather than a service
account or an agent. What they hold, and where, is not asked: an agent's area says who
maintains it, not who uses it.
*/

// The case the revision was made for: a bound, enabled person whose roles are elsewhere, or
// who holds none, still starts the agent from an open conversation.
func TestSweep_aBoundPersonWithNoRoleWhereTheAgentLives_starts(t *testing.T) {
	sales := domain.Scope{Company: "acme", Area: "sales"}
	for name, asker := range map[string]domain.Principal{
		"only Approver there":    askerHolding(domain.RoleApprover, ops),
		"Author in another area": askerHolding(domain.RoleAuthor, sales),
		"no role at all":         {Kind: domain.PrincipalUser},
	} {
		t.Run(name, func(t *testing.T) {
			c, parts := consumerWith(t, "<@U07BOT> triagem algo", func(p *consumerParts) { p.asker = asker })
			sweepAndAnswer(t, c)
			if parts.opener.calls != 1 {
				t.Errorf("opened %d runs, want one", parts.opener.calls)
			}
			if got := settledOf(t, parts.arrival.EventID); got.status != "opened" {
				t.Errorf("settled %+v, want opened", got)
			}
		})
	}
}

// A company's conversation reaches every area's agents, and a person of one area starts
// another area's agent from it.
func TestSweep_aCompanyConversation_startsAnyAreasAgentItReaches(t *testing.T) {
	sales := domain.Scope{Company: "acme", Area: "sales"}
	for _, said := range []string{"<@U07BOT> triagem algo", "<@U07BOT> propostas algo"} {
		t.Run(said, func(t *testing.T) {
			c, parts := consumerWith(t, said, func(p *consumerParts) {
				p.scopes.scope = domain.Scope{Company: "acme"}
				p.published = append(p.published,
					domain.AgentSummary{ID: "propostas", VersionID: "v1", Name: "Propostas", Scope: sales})
			})
			sweepAndAnswer(t, c)
			if parts.opener.calls != 1 {
				t.Errorf("opened %d runs, want one", parts.opener.calls)
			}
		})
	}
}

// A binding outlives the account, and it may name what is not a person. Nobody a run may act
// for is refused, in one sentence for all of them.
func TestSweep_aBindingToNobodyARunMayActFor_isRefusedAndOpensNothing(t *testing.T) {
	for name, set := range map[string]func(*consumerParts){
		"disabled or removed": func(p *consumerParts) { p.askerErr = auth.ErrBadCredential },
		"a service account": func(p *consumerParts) {
			p.asker = domain.Principal{Kind: domain.PrincipalService, Grants: askerHolding(domain.RoleAdmin, ops).Grants}
		},
		"an agent": func(p *consumerParts) {
			p.asker = domain.Principal{Kind: domain.PrincipalAgent, Grants: askerHolding(domain.RoleAdmin, ops).Grants}
		},
	} {
		t.Run(name, func(t *testing.T) {
			c, parts := consumerWith(t, "<@U07BOT> triagem algo", set)
			sweepAndAnswer(t, c)
			if parts.opener.calls != 0 {
				t.Fatal("a run opened for a binding to nobody a run may act for")
			}
			if got := settledOf(t, parts.arrival.EventID); got.status != "refused" || got.reason != "account_disabled" {
				t.Errorf("settled %+v, want refused as account_disabled", got)
			}
			if len(parts.answers.said) != 1 || !strings.Contains(parts.answers.said[0], "This account cannot start agents") {
				t.Errorf("said = %v, want the account named", parts.answers.said)
			}
		})
	}
}

// A directory that was away is not a disabled account: the ask waits.
func TestSweep_theDirectoryCouldNotBeRead_leavesTheAskPending(t *testing.T) {
	c, parts := consumerWith(t, "<@U07BOT> triagem algo", func(p *consumerParts) {
		p.askerErr = errors.New("the directory is away")
	})
	if _, err := c.Sweep(t.Context(), -time.Minute, 10); err == nil {
		t.Fatal("a failure was reported as work done")
	}
	if got := settledOf(t, parts.arrival.EventID); got.status != "pending" {
		t.Errorf("settled %+v, want the ask still pending", got)
	}
}

// A watched message runs as the principal an administrator configured, and NT-026 leaves
// that path as it is: the check is the asker's, and nobody asked.
func TestSweep_aWatchedMessage_startsWhateverItsRunAsHolds(t *testing.T) {
	c, _ := consumerWith(t, "firing alertGatewayRTMInterfaceErrors", func(p *consumerParts) {
		p.arrival.Agent = "triagem"
		p.arrival.RunAs = "usr_opsbot"
		p.arrival.AskedBy = "bot:B-alerts"
		p.arrival.Source = channel.Source{Bot: "B-alerts"}
		p.askerErr = errors.New("a watched message must not read the directory")
	})
	if opened, err := c.Sweep(t.Context(), time.Minute, 10); err != nil || opened != 1 {
		t.Fatalf("Sweep = %d, %v; want the watched message opened", opened, err)
	}
}

func TestSweep_withoutADirectory_saysSo(t *testing.T) {
	t.Parallel()
	c := channel.NewConsumer(nil, "worker-1", nil)
	if _, err := c.Sweep(t.Context(), time.Minute, 10); err == nil || !strings.Contains(err.Error(), "a directory of people") {
		t.Errorf("err = %v, want the directory named as missing", err)
	}
}

// The run was opened before the account was disabled, by a worker that died before settling.
// The ask is that run's: the new refusal follows the key like every other.
func TestSweep_aPersonDisabledAfterTheirRunOpened_settlesItOpened(t *testing.T) {
	c, parts := consumerWith(t, "<@U07BOT> triagem algo", func(p *consumerParts) {
		p.askerErr = auth.ErrBadCredential
	})
	openedByAnotherWorker(t, parts, "run_held")
	sweepAndAnswer(t, c)
	if got := settledOf(t, parts.arrival.EventID); got.status != "opened" || got.run != "run_held" {
		t.Errorf("settled %+v, want opened by run_held", got)
	}
	if len(parts.answers.said) != 0 {
		t.Errorf("said = %v, want no refusal said for an ask whose run exists", parts.answers.said)
	}
}

// The opener pins the version after the consumer judged. It is told the scope that was
// judged, so a version pinned elsewhere opens nothing, on either path.
func TestSweep_theOpener_isToldTheScopeTheAskWasJudgedIn(t *testing.T) {
	for name, tweak := range map[string]func(*consumerParts){
		"mention": nil,
		"watched": func(p *consumerParts) {
			p.arrival.Agent, p.arrival.RunAs = "triagem", "usr_opsbot"
			p.arrival.AskedBy, p.arrival.Source = "bot:B-alerts", channel.Source{Bot: "B-alerts"}
		},
	} {
		t.Run(name, func(t *testing.T) {
			c, parts := consumerWith(t, "<@U07BOT> triagem algo", func(p *consumerParts) {
				// A company's conversation, so the agent's scope is not the conversation's.
				p.scopes.scope = domain.Scope{Company: "acme"}
				if tweak != nil {
					tweak(p)
				}
			})
			sweepAndAnswer(t, c)
			if got := parts.opener.last.JudgedIn; got == nil || *got != ops {
				t.Errorf("judged in %v, want %v", got, ops)
			}
		})
	}
}

// The trigger's sentence is for the operator. Said in the conversation, it named the area
// the agent moved to and the reason somebody stopped that area.
func TestSweep_aDecline_isToldWithoutTheTriggersSentence(t *testing.T) {
	c, parts := consumerWith(t, "<@U07BOT> triagem algo", func(p *consumerParts) {
		p.opener.err = fmt.Errorf("%w: trigger: the platform is stopped: incident in acme/finance", channel.ErrWontStart)
	})
	sweepAndAnswer(t, c)
	if got := settledOf(t, parts.arrival.EventID); got.status != "refused" || got.reason != "wont_start" {
		t.Fatalf("settled %+v, want refused as wont_start", got)
	}
	if len(parts.answers.said) != 1 || !strings.Contains(parts.answers.said[0], "triagem") {
		t.Fatalf("said = %v, want the agent named once", parts.answers.said)
	}
	for _, leaked := range []string{"finance", "incident", "trigger:"} {
		if strings.Contains(parts.answers.said[0], leaked) {
			t.Errorf("said %q, which carries %q", parts.answers.said[0], leaked)
		}
	}
}

// The trigger's sentence can carry a stop's reason, which an operator typed and which may
// name a person. The log keeps the event, the agent and a code of ours, never the sentence.
func TestSweep_aDecline_logsACodeAndNotTheTriggersSentence(t *testing.T) {
	var logs bytes.Buffer
	c, _ := consumerWith(t, "<@U07BOT> triagem algo", func(p *consumerParts) {
		p.logs = &logs
		p.opener.err = fmt.Errorf("%w: %w: Follow up with ana@example.invalid",
			channel.ErrWontStart, trigger.ErrStopped)
	})
	sweepAndAnswer(t, c)
	if strings.Contains(logs.String(), "example.invalid") {
		t.Errorf("logged the stop's free text: %s", logs.String())
	}
	if !strings.Contains(logs.String(), "why=stopped") {
		t.Errorf("logged %s, want the decline's code", logs.String())
	}
}
