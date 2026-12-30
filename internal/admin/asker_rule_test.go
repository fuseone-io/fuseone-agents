package admin_test

import (
	"context"
	"slices"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/fuseone/agents/internal/admin"
	"github.com/fuseone/agents/internal/auth"
	"github.com/fuseone/agents/internal/domain"
)

/*
Who is eligible to be named to ask in a conversation (NT-026): if it names its agent, who
may start that agent, in the agent's scope; if not, who may start in the conversation's
scope, a scope above it or an area inside it. Judged by the people store; this decides only
which scope is asked.
*/

type startersByScope map[domain.Scope][]domain.UserID

func (s startersByScope) StartersNamed(_ context.Context, scope domain.Scope) ([]auth.Eligible, error) {
	var out []auth.Eligible
	for _, one := range s[scope] {
		out = append(out, auth.Eligible{ID: one, Display: string(one)})
	}
	return out, nil
}

func (s startersByScope) StartersNamedIn(ctx context.Context, _ pgx.Tx, scope domain.Scope) ([]auth.Eligible, error) {
	return s.StartersNamed(ctx, scope)
}

type listedAgents []domain.AgentSummary

func (l listedAgents) ListIn(ctx context.Context, _ pgx.Tx, scope domain.Scope, all bool) ([]domain.AgentSummary, error) {
	return l.List(ctx, scope, all)
}

func (l listedAgents) List(_ context.Context, scope domain.Scope, _ bool) ([]domain.AgentSummary, error) {
	var out []domain.AgentSummary
	for _, one := range l {
		if scope.Contains(one.Scope) {
			out = append(out, one)
		}
	}
	return out, nil
}

var (
	ruleCompany = domain.Scope{Company: "acme"}
	ruleOps     = domain.Scope{Company: "acme", Area: "ops"}
	ruleCx      = domain.Scope{Company: "acme", Area: "cx"}
)

func askerRule() *admin.AskerRule {
	return admin.NewAskerRule(
		startersByScope{
			ruleOps:     {"usr_ops"},
			ruleCx:      {"usr_cx"},
			ruleCompany: {"usr_ops", "usr_cx", "usr_company"},
		},
		listedAgents{{ID: "triagem", Scope: ruleOps}},
	)
}

func TestAskerRule_aConversationNamingItsAgent_asksTheAgentsScope(t *testing.T) {
	t.Parallel()
	conv := admin.Conversation{Scope: ruleCompany, Agent: "triagem"}
	bad, err := askerRule().Ineligible(t.Context(), nil, conv, []domain.UserID{"usr_ops", "usr_cx"})
	if err != nil {
		t.Fatalf("Ineligible: %v", err)
	}
	if !slices.Equal(bad, []domain.UserID{"usr_cx"}) {
		t.Errorf("ineligible %v, want the person who may not start triagem", bad)
	}
}

func TestAskerRule_aConversationNamingNoAgent_asksItsOwnScope(t *testing.T) {
	t.Parallel()
	conv := admin.Conversation{Scope: ruleCompany}
	bad, err := askerRule().Ineligible(t.Context(), nil, conv, []domain.UserID{"usr_ops", "usr_cx", "usr_eve"})
	if err != nil {
		t.Fatalf("Ineligible: %v", err)
	}
	if !slices.Equal(bad, []domain.UserID{"usr_eve"}) {
		t.Errorf("ineligible %v, want only the person who may start nothing here", bad)
	}
}

// An agent the conversation's scope does not publish has nobody who may start it from
// here: everybody added is ineligible, rather than judged in some other scope.
func TestAskerRule_anAgentNotPublishedInTheScope_admitsNobody(t *testing.T) {
	t.Parallel()
	conv := admin.Conversation{Scope: ruleCx, Agent: "triagem"}
	bad, err := askerRule().Ineligible(t.Context(), nil, conv, []domain.UserID{"usr_ops", "usr_cx"})
	if err != nil {
		t.Fatalf("Ineligible: %v", err)
	}
	if !slices.Equal(bad, []domain.UserID{"usr_ops", "usr_cx"}) {
		t.Errorf("ineligible %v, want everybody", bad)
	}
}

func TestAskerRule_eligible_isWhatThePickerOffers(t *testing.T) {
	t.Parallel()
	found, err := askerRule().Eligible(t.Context(), admin.Conversation{Scope: ruleCompany, Agent: "triagem"})
	if err != nil {
		t.Fatalf("Eligible: %v", err)
	}
	if len(found) != 1 || found[0].ID != "usr_ops" {
		t.Errorf("eligible %+v, want who may start triagem", found)
	}
}
