package httpapi

import (
	"context"
	"errors"
	"testing"

	"github.com/fuseone/agents/internal/admin"
	"github.com/fuseone/agents/internal/domain"
	"github.com/fuseone/agents/internal/httpapi/openapi"
	"github.com/fuseone/agents/internal/settings"
)

// countingPeople is the directory, counting its reads, failing them when told to.
type countingPeople struct {
	fakePeople
	reads int
	fail  error
}

func (c *countingPeople) People(ctx context.Context) ([]domain.Person, error) {
	c.reads++
	if c.fail != nil {
		return nil, c.fail
	}
	return c.fakePeople.People(ctx)
}

func anaInFinance() domain.Person {
	return domain.Person{ID: "usr_ana", Kind: domain.PrincipalUser,
		Grants: []domain.HeldGrant{{Grant: domain.Grant{Scope: financeScope, Role: domain.RoleAuthor}}}}
}

/*
The door is judged inside the binding's transaction, which already holds a connection of
the pool. A directory read from there asks the pool for a second one, and with the pool
spent by writers doing the same, each waits for a connection another holds. So what the
door needs of the directory is read before, and judging it reads nothing.
*/
func TestBindingAllowed_judgedInsideTheWrite_readsNoDirectory(t *testing.T) {
	t.Parallel()
	people := &countingPeople{fakePeople: fakePeople{listed: []domain.Person{anaInFinance()}}}
	s := scopedChannelServer(&channelSpy{}).WithPeople(people)
	var refused *openapi.ForbiddenApplicationProblemPlusJSONResponse
	allow, err := s.bindingAllowed(asAreaAdmin(financeScope), "usr_ana", &refused)
	if err != nil {
		t.Fatalf("bindingAllowed: %v", err)
	}

	people.reads = 0
	if err := allow(settings.ScopeArea, financeScope); err != nil {
		t.Fatalf("allow: %v, want Ana bound inside her area", err)
	}
	if people.reads != 0 {
		t.Fatalf("the door read the directory %d times inside the write, want none", people.reads)
	}
}

// A directory that cannot answer is the platform failing, not a request that was wrong.
func TestBindConversationIdentity_theDirectoryFails_isAnInternalError(t *testing.T) {
	t.Parallel()
	people := &countingPeople{fail: errors.New("directory unavailable")}
	s := scopedChannelServer(&channelSpy{}).WithPeople(people)

	_, err := s.BindConversationIdentity(asAreaAdmin(financeScope), openapi.BindConversationIdentityRequestObject{
		Name: "acme-slack", Conversation: "C-sec", Account: "U-ana",
		Body: &openapi.BindConversationIdentityJSONRequestBody{Principal: "usr_ana"},
	})

	if err == nil {
		t.Fatal("answered as a request, want an internal error")
	}
}

/*
On the installation's connection anybody enabled may be linked, with or without a role:
but somebody. An id that names nobody, or somebody disabled, was linked and answered
with success, and the account then held for them refused the real person after it. The
save names the people the picker offers.
*/
func TestBindConversationIdentity_onThePlatformsConnection_somebodyThePickerWouldNotOffer_isRefused(t *testing.T) {
	t.Parallel()
	gone := domain.Person{ID: "usr_gone", Display: "Gone", Kind: domain.PrincipalUser, Disabled: true}
	service := domain.Person{ID: "svc_bot", Display: "Bot", Kind: domain.PrincipalService}
	for _, who := range []string{"usr_nobody", "usr_gone", "svc_bot"} {
		t.Run(who, func(t *testing.T) {
			t.Parallel()
			spy := &channelSpy{listed: []admin.Channel{{Name: "acme-slack", At: settings.ScopeInstallation}}}
			s := scopedChannelServer(spy, gone, service)

			resp := bindIn(s, asInstallation(domain.RoleAdmin), "acme-slack", who)

			if !is[openapi.BindConversationIdentity400ApplicationProblemPlusJSONResponse](resp) || len(spy.bound) != 0 {
				t.Fatalf("response = %T, bound = %+v; want refused and nothing linked", resp, spy.bound)
			}
		})
	}
}
