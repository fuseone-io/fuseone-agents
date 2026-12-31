package httpapi

import (
	"testing"

	"github.com/fuseone/agents/internal/admin"
	"github.com/fuseone/agents/internal/domain"
	"github.com/fuseone/agents/internal/httpapi/openapi"
	"github.com/fuseone/agents/internal/settings"
)

func personIn(id, display string, scope domain.Scope) domain.Person {
	return domain.Person{ID: id, Display: display, Kind: domain.PrincipalUser,
		Grants: []domain.HeldGrant{{Grant: domain.Grant{Scope: scope, Role: domain.RoleAuthor}}}}
}

func bindablePeopleServer(people ...domain.Person) *Server {
	spy := &channelSpy{listed: []admin.Channel{
		{Name: "finance-slack", At: settings.ScopeArea, Stored: financeScope},
		{Name: "acme-slack"},
	}}
	return scopedChannelServer(spy, people...)
}

/*
The picker an area's administrator links from. /admin/people is the directory, answered
at the installation only, so from it their picker was empty. The people offered are the
ones a link on their connection may name, and no others of the directory.
*/
func TestListChannelBindablePeople_onAnAreasConnection_offersThePeopleInsideIt(t *testing.T) {
	t.Parallel()
	disabled := personIn("usr_gone", "Gone", financeScope)
	disabled.Disabled = true
	s := bindablePeopleServer(
		personIn("usr_ana", "Ana", financeScope),
		personIn("usr_bob", "Bob", domain.Scope{Company: "acme", Area: "ops"}),
		disabled)

	resp, err := s.ListChannelBindablePeople(asAreaAdmin(financeScope),
		openapi.ListChannelBindablePeopleRequestObject{Name: "finance-slack"})
	if err != nil {
		t.Fatalf("ListChannelBindablePeople: %v", err)
	}
	items := resp.(openapi.ListChannelBindablePeople200JSONResponse).Items
	if len(items) != 1 || items[0].Id != "usr_ana" || items[0].Display != "Ana" {
		t.Fatalf("items = %+v, want Ana only", items)
	}
}

// The installation's connection is linked by the platform; an area's administrator is
// not shown its directory.
func TestListChannelBindablePeople_onTheInstallationsConnection_anAreasAdministratorIsRefused(t *testing.T) {
	t.Parallel()
	s := bindablePeopleServer(personIn("usr_ana", "Ana", financeScope))

	resp, err := s.ListChannelBindablePeople(asAreaAdmin(financeScope),
		openapi.ListChannelBindablePeopleRequestObject{Name: "acme-slack"})
	if err != nil {
		t.Fatalf("ListChannelBindablePeople: %v", err)
	}
	if _, ok := resp.(openapi.ListChannelBindablePeople403ApplicationProblemPlusJSONResponse); !ok {
		t.Fatalf("response = %T, want refused", resp)
	}
}

func TestListChannelBindablePeople_aConnectionThatDoesNotExist_isNotFound(t *testing.T) {
	t.Parallel()
	s := bindablePeopleServer()

	resp, err := s.ListChannelBindablePeople(asInstallation(domain.RoleAdmin),
		openapi.ListChannelBindablePeopleRequestObject{Name: "nobody-slack"})
	if err != nil {
		t.Fatalf("ListChannelBindablePeople: %v", err)
	}
	if _, ok := resp.(openapi.ListChannelBindablePeople404ApplicationProblemPlusJSONResponse); !ok {
		t.Fatalf("response = %T, want not found", resp)
	}
}
