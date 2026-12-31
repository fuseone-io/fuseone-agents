package httpapi

import (
	"context"
	"testing"

	"github.com/fuseone/agents/internal/admin"
	"github.com/fuseone/agents/internal/domain"
	"github.com/fuseone/agents/internal/httpapi/openapi"
	"github.com/fuseone/agents/internal/settings"
)

/*
Who may link an account inside one conversation, and who is shown it.

A binding lends a person's authority to whoever holds the account, so linking
inside a conversation is behind the door linking on the connection is behind.
An administrator of the area that owns a conversation on the platform's
connection may change the conversation, and may not lend anybody's authority
on that connection: otherwise they could link their own Slack account to a
platform administrator and ask and approve there as them.
*/

func bindIn(s *Server, ctx context.Context, conn, who string) openapi.BindConversationIdentityResponseObject {
	resp, _ := s.BindConversationIdentity(ctx, openapi.BindConversationIdentityRequestObject{
		Name: conn, Conversation: "C-sec", Account: "U-" + who,
		Body: &openapi.BindConversationIdentityJSONRequestBody{Principal: who},
	})
	return resp
}

func TestBindConversationIdentity_onThePlatformsConnection_anAreasAdministratorLinksNobody(t *testing.T) {
	t.Parallel()
	spy := &channelSpy{listed: []admin.Channel{{Name: "acme-slack", At: settings.ScopeInstallation}}}
	s := scopedChannelServer(spy, domain.Person{ID: "usr_lara"})

	resp := bindIn(s, asAreaAdmin(cxScope), "acme-slack", "usr_lara")

	if !is[openapi.BindConversationIdentity403ApplicationProblemPlusJSONResponse](resp) {
		t.Fatalf("response = %T, want refused", resp)
	}
	if len(spy.bound) != 0 {
		t.Errorf("bound = %+v, want nobody", spy.bound)
	}
}

// The person needs no role where the conversation is: that is what linking
// inside one conversation is for.
func TestBindConversationIdentity_onThePlatformsConnection_thePlatformLinksAPersonWithNoRole(t *testing.T) {
	t.Parallel()
	spy := &channelSpy{listed: []admin.Channel{{Name: "acme-slack", At: settings.ScopeInstallation}}}
	s := scopedChannelServer(spy, domain.Person{ID: "usr_lara", Display: "Lara", Kind: domain.PrincipalUser})

	resp := bindIn(s, asInstallation(domain.RoleAdmin), "acme-slack", "usr_lara")

	if !is[openapi.BindConversationIdentity204Response](resp) {
		t.Fatalf("response = %T, want linked", resp)
	}
	if len(spy.bound) != 1 || spy.bound[0].Conversation != "C-sec" || spy.bound[0].Display != "Lara" {
		t.Errorf("bound = %+v, want Lara in C-sec", spy.bound)
	}
}

func TestUnbindConversationIdentity_onThePlatformsConnection_anAreasAdministratorIsRefused(t *testing.T) {
	t.Parallel()
	spy := &channelSpy{listed: []admin.Channel{{Name: "acme-slack", At: settings.ScopeInstallation}}}
	s := scopedChannelServer(spy)

	resp, _ := s.UnbindConversationIdentity(asAreaAdmin(cxScope), openapi.UnbindConversationIdentityRequestObject{
		Name: "acme-slack", Conversation: "C-sec", Account: "U-lara",
	})

	if !is[openapi.UnbindConversationIdentity403ApplicationProblemPlusJSONResponse](resp) {
		t.Fatalf("response = %T, want refused", resp)
	}
	if spy.unbound != "" {
		t.Errorf("unbound %q, want nothing", spy.unbound)
	}
}

// Shown on its conversation, and never in the connection's strip, where it
// would read as an account that speaks in every conversation.
func TestListChannels_aConversationBinding_isShownOnItsConversationOnly(t *testing.T) {
	t.Parallel()
	spy := &channelSpy{
		listed: []admin.Channel{{Name: "acme-slack", At: settings.ScopeInstallation, Conversations: []admin.Conversation{
			{ID: "C-sec", Scope: cxScope, Enabled: true}, {ID: "C-alerts", Scope: cxScope, Enabled: true},
		}}},
		bound: []admin.ChannelIdentity{
			{Channel: "acme-slack", Account: "U-ana", Principal: "usr_ana"},
			{Channel: "acme-slack", Conversation: "C-sec", Account: "U-lara", Principal: "usr_lara"},
		},
	}
	s := scopedChannelServer(spy)

	resp, err := s.ListChannels(asInstallation(domain.RoleAdmin), openapi.ListChannelsRequestObject{})
	if err != nil {
		t.Fatalf("ListChannels: %v", err)
	}
	card := resp.(openapi.ListChannels200JSONResponse).Items[0]
	if got := *card.Identities; len(got) != 1 || got[0].Account != "U-ana" {
		t.Errorf("connection strip = %+v, want only U-ana", got)
	}
	for _, conv := range card.Conversations {
		want := map[string]string{"C-sec": "U-lara"}[conv.Id]
		switch {
		case want == "" && conv.Identities != nil:
			t.Errorf("%s shows %+v, want none", conv.Id, *conv.Identities)
		case want != "" && (conv.Identities == nil || (*conv.Identities)[0].Account != want):
			t.Errorf("%s shows %v, want %s", conv.Id, conv.Identities, want)
		}
	}
}
