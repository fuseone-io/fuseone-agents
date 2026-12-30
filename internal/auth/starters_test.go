package auth_test

import (
	"slices"
	"testing"

	"github.com/fuseone/agents/internal/auth"
	"github.com/fuseone/agents/internal/domain"
)

/*
Who may be named to ask in a conversation (NT-026): a person who holds run:trigger in the
scope given, in a scope above it, or in an area inside it.

The rule is Contains in either direction, and the SQL is its second statement, so the table
drives both. The direction that fails quietly is an area grant reaching a sibling area, or a
company grant answering for another company.
*/
func TestStartersNamed_agreesWithContainsInEitherDirection(t *testing.T) {
	dir, _ := directoryFor(t)
	held := []domain.Scope{
		{Company: domain.Installation},
		{Company: "acme"},
		{Company: "acme", Area: "ops"},
		{Company: "acme", Area: "cx"},
		{Company: "other", Area: "ops"},
	}
	people := map[string]domain.Scope{}
	for _, scope := range held {
		person := personIn(t, dir, "author-"+string(scope.Company)+"-"+string(scope.Area))
		if err := dir.SetGrants(t.Context(), person,
			[]domain.Grant{{Scope: scope, Role: domain.RoleAuthor}}, "test"); err != nil {
			t.Fatalf("SetGrants %+v: %v", scope, err)
		}
		people[person] = scope
	}

	for _, asked := range []domain.Scope{
		{Company: "acme", Area: "ops"},
		{Company: "acme"},
		{Company: "other", Area: "ops"},
	} {
		found, err := dir.StartersNamed(t.Context(), asked)
		if err != nil {
			t.Fatalf("StartersNamed %+v: %v", asked, err)
		}
		for person, scope := range people {
			listed := slices.ContainsFunc(found, func(e auth.Eligible) bool { return string(e.ID) == person })
			if want := scope.Contains(asked) || asked.Contains(scope); listed != want {
				t.Errorf("grant %+v asked %+v: listed = %v, want %v", scope, asked, listed, want)
			}
		}
	}
}

// Only people who may start: an Approver may not, and neither may somebody disabled or a
// service account, whatever role it holds.
func TestStartersNamed_leavesOutWhoMayNotStartOrIsNotAPerson(t *testing.T) {
	dir, pool := directoryFor(t)
	ops := domain.Scope{Company: "acme", Area: "ops"}
	for _, one := range []struct {
		name string
		role domain.Role
	}{{"author", domain.RoleAuthor}, {"approver", domain.RoleApprover}, {"gone", domain.RoleAuthor}, {"robot", domain.RoleAdmin}} {
		person := personIn(t, dir, one.name)
		if err := dir.SetGrants(t.Context(), person, []domain.Grant{{Scope: ops, Role: one.role}}, "test"); err != nil {
			t.Fatalf("SetGrants: %v", err)
		}
		switch one.name {
		case "gone":
			if _, err := pool.Exec(t.Context(), `update principals set disabled_at = now() where principal_id = $1`, person); err != nil {
				t.Fatal(err)
			}
		case "robot":
			if _, err := pool.Exec(t.Context(), `update principals set kind = 'service' where principal_id = $1`, person); err != nil {
				t.Fatal(err)
			}
		}
	}
	found, err := dir.StartersNamed(t.Context(), ops)
	if err != nil {
		t.Fatalf("StartersNamed: %v", err)
	}
	if len(found) != 1 || found[0].Display != "author" {
		t.Errorf("found %+v, want only the author", found)
	}
}
