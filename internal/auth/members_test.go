package auth_test

import (
	"slices"
	"testing"

	"github.com/fuseone/agents/internal/auth"
	"github.com/fuseone/agents/internal/domain"
)

/*
Who may be named to ask in a conversation (NT-026, Revision 1): an enabled person who holds
any role in the scope given, in a scope above it, or in an area inside it.

The rule is Contains in either direction, and the SQL is its second statement, so the table
drives both. The direction that fails quietly is an area grant reaching a sibling area, or a
company grant answering for another company.
*/
func TestMembersNamed_agreesWithContainsInEitherDirection(t *testing.T) {
	dir, _ := directoryFor(t)
	held := []domain.Scope{
		{Company: domain.Installation},
		{Company: "acme"},
		{Company: "acme", Area: "ops"},
		{Company: "acme", Area: "cx"},
		{Company: "other", Area: "ops"},
	}
	people := map[string]domain.Scope{}
	// Roles that start nothing, so the answer cannot be the old run:trigger one.
	roles := []domain.Role{domain.RoleAuditor, domain.RoleApprover}
	for i, scope := range held {
		person := personIn(t, dir, "member-"+string(scope.Company)+"-"+string(scope.Area))
		if err := dir.SetGrants(t.Context(), person,
			[]domain.Grant{{Scope: scope, Role: roles[i%len(roles)]}}, "test"); err != nil {
			t.Fatalf("SetGrants %+v: %v", scope, err)
		}
		people[person] = scope
	}

	for _, asked := range []domain.Scope{
		{Company: "acme", Area: "ops"},
		{Company: "acme"},
		{Company: "other", Area: "ops"},
	} {
		found, err := dir.MembersNamed(t.Context(), asked)
		if err != nil {
			t.Fatalf("MembersNamed %+v: %v", asked, err)
		}
		for person, scope := range people {
			listed := slices.ContainsFunc(found, func(e auth.Eligible) bool { return string(e.ID) == person })
			if want := scope.Contains(asked) || asked.Contains(scope); listed != want {
				t.Errorf("grant %+v asked %+v: listed = %v, want %v", scope, asked, listed, want)
			}
		}
	}
}

// Any role counts, and only enabled people: somebody disabled, a service account and an
// agent are left out whatever role they hold.
func TestMembersNamed_leavesOutWhoIsNotAnEnabledPerson(t *testing.T) {
	dir, pool := directoryFor(t)
	ops := domain.Scope{Company: "acme", Area: "ops"}
	for _, one := range []struct {
		name string
		role domain.Role
		set  string
	}{
		{"author", domain.RoleAuthor, ""},
		{"approver", domain.RoleApprover, ""},
		{"auditor", domain.RoleAuditor, ""},
		{"gone", domain.RoleAuthor, `update principals set disabled_at = now() where principal_id = $1`},
		{"robot", domain.RoleAdmin, `update principals set kind = 'service' where principal_id = $1`},
		{"helper", domain.RoleAdmin, `update principals set kind = 'agent' where principal_id = $1`},
	} {
		person := personIn(t, dir, one.name)
		if err := dir.SetGrants(t.Context(), person, []domain.Grant{{Scope: ops, Role: one.role}}, "test"); err != nil {
			t.Fatalf("SetGrants: %v", err)
		}
		if one.set != "" {
			if _, err := pool.Exec(t.Context(), one.set, person); err != nil {
				t.Fatal(err)
			}
		}
	}
	found, err := dir.MembersNamed(t.Context(), ops)
	if err != nil {
		t.Fatalf("MembersNamed: %v", err)
	}
	var names []string
	for _, one := range found {
		names = append(names, one.Display)
	}
	slices.Sort(names)
	if !slices.Equal(names, []string{"approver", "auditor", "author"}) {
		t.Errorf("found %v, want the three enabled people", names)
	}
}
