package httpapi

import (
	"context"
	"slices"
	"testing"

	"github.com/fuseone/agents/internal/admin"
	"github.com/fuseone/agents/internal/auth"
	"github.com/fuseone/agents/internal/domain"
	"github.com/fuseone/agents/internal/httpapi/openapi"
	"github.com/fuseone/agents/internal/ledger"
)

/*
Who may ask in a conversation, through the API (NT-026). The field reaches the administration
as given, absent staying absent so the stored list is kept; the listing says it back; and the
picker's listing answers the people the save accepts, at the conversation's own door.
*/

func TestPutConversation_askers_reachTheAdministrationAsGiven(t *testing.T) {
	t.Parallel()
	for name, given := range map[string]*[]string{
		"absent": nil,
		"empty":  {},
		"filled": {"usr_ana", "usr_bia"},
	} {
		spy := &channelSpy{}
		s := NewServer(ledger.NewMemory(), "test").WithChannels(spy, nil)
		resp, err := s.PutConversation(as(domain.RoleCurator), openapi.PutConversationRequestObject{
			Name: "acme-slack", Conversation: "C-ask",
			Body: &openapi.PutConversationJSONRequestBody{Company: "default", Area: ptr("platform"), Askers: given},
		})
		if err != nil {
			t.Fatalf("%s: PutConversation: %v", name, err)
		}
		if _, ok := resp.(openapi.PutConversation204Response); !ok {
			t.Fatalf("%s: response = %T, want accepted", name, resp)
		}
		got := spy.putConv.Askers
		switch {
		case given == nil && got != nil:
			t.Errorf("%s: carried %v, want absent so the stored list is kept", name, *got)
		case given != nil && (got == nil || !slices.Equal(usersAsStrings(*got), *given)):
			t.Errorf("%s: carried %v, want %v", name, got, *given)
		}
	}
}

func TestListChannels_saysWhoMayAskInAConversation(t *testing.T) {
	t.Parallel()
	askers := []domain.UserID{"usr_ana"}
	if got := askersOut(&askers); got == nil || !slices.Equal(*got, []string{"usr_ana"}) {
		t.Errorf("listed %v, want the stored list", got)
	}
	if got := askersOut(nil); got != nil {
		t.Errorf("listed %v for no list, want absent", *got)
	}
}

type eligibleAskersSpy struct{ asked admin.Conversation }

func (e *eligibleAskersSpy) Eligible(_ context.Context, conv admin.Conversation) ([]auth.Eligible, error) {
	e.asked = conv
	return []auth.Eligible{{ID: "usr_ana", Display: "Ana"}}, nil
}

func curatorOf(scope domain.Scope) context.Context {
	return auth.WithPrincipal(context.Background(), domain.Principal{
		ID: "usr_cur", Kind: domain.PrincipalUser,
		Grants: []domain.Grant{{Scope: scope, Role: domain.RoleCurator}},
	})
}

func TestListEligibleAskers_answersAnAreasCuratorForTheirArea(t *testing.T) {
	t.Parallel()
	ops := domain.Scope{Company: "acme", Area: "ops"}
	spy := &eligibleAskersSpy{}
	s := NewServer(ledger.NewMemory(), "test").WithEligibleAskers(spy)
	resp, err := s.ListEligibleAskers(curatorOf(ops), openapi.ListEligibleAskersRequestObject{
		Params: openapi.ListEligibleAskersParams{Company: "acme", Area: ptr("ops"), Agent: ptr("triagem")},
	})
	if err != nil {
		t.Fatalf("ListEligibleAskers: %v", err)
	}
	got, ok := resp.(openapi.ListEligibleAskers200JSONResponse)
	if !ok || len(got.Items) != 1 || got.Items[0].Id != "usr_ana" || got.Items[0].Display != "Ana" {
		t.Fatalf("response = %+v, want Ana by id and name", resp)
	}
	if spy.asked.Scope != ops || spy.asked.Agent != "triagem" {
		t.Errorf("asked about %+v, want the conversation the picker described", spy.asked)
	}
}

func TestListEligibleAskers_refusesASiblingArea(t *testing.T) {
	t.Parallel()
	s := NewServer(ledger.NewMemory(), "test").WithEligibleAskers(&eligibleAskersSpy{})
	resp, err := s.ListEligibleAskers(curatorOf(domain.Scope{Company: "acme", Area: "ops"}),
		openapi.ListEligibleAskersRequestObject{
			Params: openapi.ListEligibleAskersParams{Company: "acme", Area: ptr("cx")},
		})
	if err != nil {
		t.Fatalf("ListEligibleAskers: %v", err)
	}
	if _, ok := resp.(openapi.ListEligibleAskers403ApplicationProblemPlusJSONResponse); !ok {
		t.Errorf("response = %T, want forbidden", resp)
	}
}

// An Author may start agents and may not configure the conversation: the door is the
// conversation's, not the permission the list is about.
func TestListEligibleAskers_refusesSomebodyWhoCannotConfigureTheConversation(t *testing.T) {
	t.Parallel()
	ops := domain.Scope{Company: "acme", Area: "ops"}
	author := auth.WithPrincipal(context.Background(), domain.Principal{
		ID: "usr_aut", Kind: domain.PrincipalUser,
		Grants: []domain.Grant{{Scope: ops, Role: domain.RoleAuthor}},
	})
	s := NewServer(ledger.NewMemory(), "test").WithEligibleAskers(&eligibleAskersSpy{})
	resp, err := s.ListEligibleAskers(author, openapi.ListEligibleAskersRequestObject{
		Params: openapi.ListEligibleAskersParams{Company: "acme", Area: ptr("ops")},
	})
	if err != nil {
		t.Fatalf("ListEligibleAskers: %v", err)
	}
	if _, ok := resp.(openapi.ListEligibleAskers403ApplicationProblemPlusJSONResponse); !ok {
		t.Errorf("response = %T, want forbidden", resp)
	}
}
