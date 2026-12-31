package httpapi

import (
	"reflect"
	"testing"

	"github.com/fuseone/agents/internal/admin"
	"github.com/fuseone/agents/internal/domain"
	"github.com/fuseone/agents/internal/httpapi/openapi"
	"github.com/fuseone/agents/internal/settings"
)

var opsScope = domain.Scope{Company: "acme", Area: "ops"}

// beforeAndAfter is the same caller asking about one name twice: before a connection of
// that name exists, and once a sibling area has it.
func beforeAndAfter(ask func(*Server) any) (before, after any) {
	absent := scopedChannelServer(&channelSpy{}, personIn("usr_ana", "Ana", cxScope))
	present := scopedChannelServer(&channelSpy{listed: []admin.Channel{
		{Name: "ops-slack", At: settings.ScopeArea, Stored: opsScope},
	}}, personIn("usr_ana", "Ana", cxScope))
	return ask(absent), ask(present)
}

/*
A connection of a sibling area is not listed to the caller, and these doors must not
list it either: a refusal naming the permission and the area it was asked in says the
connection exists and whose it is. The caller is answered as though there were none,
word for word.
*/
func TestConversationLinkDoors_aSiblingAreasConnection_isAnsweredAsOneThatDoesNotExist(t *testing.T) {
	t.Parallel()
	ctx := asAreaAdmin(cxScope)
	doors := map[string]func(*Server) any{
		"picker": func(s *Server) any {
			resp, _ := s.ListChannelBindablePeople(ctx, openapi.ListChannelBindablePeopleRequestObject{Name: "ops-slack"})
			return resp
		},
		"link": func(s *Server) any { return bindIn(s, ctx, "ops-slack", "usr_ana") },
		"unlink": func(s *Server) any {
			resp, _ := s.UnbindConversationIdentity(ctx, openapi.UnbindConversationIdentityRequestObject{
				Name: "ops-slack", Conversation: "C-sec", Account: "U-ana"})
			return resp
		},
	}
	for name, ask := range doors {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			before, after := beforeAndAfter(ask)
			if !reflect.DeepEqual(before, after) {
				t.Fatalf("absent = %#v, a sibling's = %#v; want the same answer", before, after)
			}
			if !answersNotFound(before) {
				t.Fatalf("answer = %T, want not found", before)
			}
		})
	}
}

// The connection went while the editor was open: whoever could remove the link has
// nothing left to remove, and that is done.
func TestUnbindConversationIdentity_aConnectionThatIsGone_isDoneForThePlatform(t *testing.T) {
	t.Parallel()
	s := scopedChannelServer(&channelSpy{})

	resp, err := s.UnbindConversationIdentity(asInstallation(domain.RoleAdmin), openapi.UnbindConversationIdentityRequestObject{
		Name: "gone-slack", Conversation: "C-sec", Account: "U-ana"})

	if err != nil || !is[openapi.UnbindConversationIdentity204Response](resp) {
		t.Fatalf("response = %T, %v; want done", resp, err)
	}
}

func answersNotFound(resp any) bool {
	switch resp.(type) {
	case openapi.ListChannelBindablePeople404ApplicationProblemPlusJSONResponse,
		openapi.BindConversationIdentity404ApplicationProblemPlusJSONResponse,
		openapi.UnbindConversationIdentity404ApplicationProblemPlusJSONResponse:
		return true
	}
	return false
}
