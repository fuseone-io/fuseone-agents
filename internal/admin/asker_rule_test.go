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
Who is eligible to be named to ask in a conversation (NT-026, Revision 1): the people of its
scope, a scope above it or an area inside it, whatever agent it names. Judged by the people
store; this decides only which scope is asked.
*/

type membersByScope map[domain.Scope][]domain.UserID

func (s membersByScope) MembersNamed(_ context.Context, scope domain.Scope) ([]auth.Eligible, error) {
	var out []auth.Eligible
	for _, one := range s[scope] {
		out = append(out, auth.Eligible{ID: one, Display: string(one)})
	}
	return out, nil
}

func (s membersByScope) MembersNamedIn(ctx context.Context, _ pgx.Tx, scope domain.Scope) ([]auth.Eligible, error) {
	return s.MembersNamed(ctx, scope)
}

var (
	ruleCompany = domain.Scope{Company: "acme"}
	ruleOps     = domain.Scope{Company: "acme", Area: "ops"}
	ruleCx      = domain.Scope{Company: "acme", Area: "cx"}
)

func askerRule() *admin.AskerRule {
	return admin.NewAskerRule(membersByScope{
		ruleOps:     {"usr_ops"},
		ruleCx:      {"usr_cx"},
		ruleCompany: {"usr_ops", "usr_cx", "usr_company"},
	})
}

// The agent's area says who maintains it, not who uses it: a conversation naming its agent
// asks its own scope like any other.
func TestAskerRule_aConversationNamingItsAgent_asksItsOwnScope(t *testing.T) {
	t.Parallel()
	conv := admin.Conversation{Scope: ruleCompany, Agent: "triagem"}
	bad, err := askerRule().Ineligible(t.Context(), nil, conv, []domain.UserID{"usr_ops", "usr_cx", "usr_eve"})
	if err != nil {
		t.Fatalf("Ineligible: %v", err)
	}
	if !slices.Equal(bad, []domain.UserID{"usr_eve"}) {
		t.Errorf("ineligible %v, want only the person with nothing here", bad)
	}
}

func TestAskerRule_anAreasConversation_leavesOutASiblingArea(t *testing.T) {
	t.Parallel()
	conv := admin.Conversation{Scope: ruleCx}
	bad, err := askerRule().Ineligible(t.Context(), nil, conv, []domain.UserID{"usr_ops", "usr_cx"})
	if err != nil {
		t.Fatalf("Ineligible: %v", err)
	}
	if !slices.Equal(bad, []domain.UserID{"usr_ops"}) {
		t.Errorf("ineligible %v, want the sibling area's person", bad)
	}
}

func TestAskerRule_eligible_isWhatThePickerOffers(t *testing.T) {
	t.Parallel()
	found, err := askerRule().Eligible(t.Context(), admin.Conversation{Scope: ruleCompany, Agent: "triagem"})
	if err != nil {
		t.Fatalf("Eligible: %v", err)
	}
	if len(found) != 3 {
		t.Errorf("eligible %+v, want the company's three people", found)
	}
}
