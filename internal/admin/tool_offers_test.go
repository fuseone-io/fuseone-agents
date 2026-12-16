package admin_test

import (
	"context"
	"os"
	"slices"
	"testing"

	"github.com/fuseone/agents/internal/admin"
	"github.com/fuseone/agents/internal/domain"
	"github.com/fuseone/agents/internal/testdb"
)

const twoVersions = domain.ToolID("jira.edit")

// answersTwoVersions is a server giving one worker v1 and the next v2, the
// second publishing last.
func answersTwoVersions(t *testing.T, curator *admin.Curator) {
	t.Helper()
	offer(t, curator, "w1", "v1")
	offer(t, curator, "w2", "v2")
}

func offer(t *testing.T, curator *admin.Curator, worker, digest string) {
	t.Helper()
	tool := definedTool(twoVersions, "jira", digest, "Edit an issue, "+digest, `{"type":"object"}`)
	publish(t, curator, standalone([]domain.ToolEntry{tool}))
	if err := curator.HoldToolOffers(t.Context(), worker, []domain.ToolEntry{tool}); err != nil {
		t.Fatalf("HoldToolOffers: %v", err)
	}
}

func ruleOn(t *testing.T, curator *admin.Curator, effect domain.Effect, digest string, also ...string) {
	t.Helper()
	if err := curator.Classify(t.Context(), domain.Scope{}, domain.ToolClassification{
		Tool: twoVersions, Effect: effect, Digest: digest, AlsoJudged: also, By: "ana",
	}); err != nil {
		t.Fatalf("Classify: %v", err)
	}
}

func rulingInForce(t *testing.T, curator *admin.Curator) domain.ToolClassification {
	t.Helper()
	all, err := curator.List(t.Context(), domain.Scope{})
	if err != nil || len(all) != 1 {
		t.Fatalf("List = %+v, %v", all, err)
	}
	return all[0]
}

/*
The production failure: two workers, two versions, one approval.

Approving the version on screen left the other worker refusing the tool, and
approving again only swapped which one refused.
*/
func TestClassify_theSecondVersionApproved_leavesTheFirstApproved(t *testing.T) {
	curator := admin.NewCurator(testdb.Isolated(t))
	answersTwoVersions(t, curator)
	ruleOn(t, curator, domain.EffectRead, "v1")
	ruleOn(t, curator, domain.EffectRead, "v2")

	if r := rulingInForce(t, curator); !r.Judged("v1") || !r.Judged("v2") {
		t.Errorf("ruling = %+v, want both versions judged", r)
	}
	if got := toolNamed(t, curator, twoVersions); got.Stale || got.Effect != domain.EffectRead {
		t.Errorf("tool = %+v, want it running", got)
	}
}

// A version only one worker holds is refused there, so the screen must say so
// even when the version published last is the approved one.
func TestTools_oneWorkerHoldsAnUnjudgedVersion_itIsTheOneToReview(t *testing.T) {
	curator := admin.NewCurator(testdb.Isolated(t))
	answersTwoVersions(t, curator)
	ruleOn(t, curator, domain.EffectRead, "v2")

	got := toolNamed(t, curator, twoVersions)
	if !got.Stale || got.Digest != "v1" || got.Description != "Edit an issue, v1" || got.Effect != domain.EffectUnknown {
		t.Errorf("tool = %+v, want v1 awaiting review", got)
	}
	if !slices.Equal(got.AlsoOffered, []string{"v2"}) {
		t.Errorf("also offered = %v, want v2", got.AlsoOffered)
	}
}

// One review naming every version on offer settles all of them, with another
// decision too.
func TestClassify_everyVersionNamed_settlesAllOfThemWithTheNewDecision(t *testing.T) {
	curator := admin.NewCurator(testdb.Isolated(t))
	answersTwoVersions(t, curator)
	ruleOn(t, curator, domain.EffectRead, "v2", "v1")
	ruleOn(t, curator, domain.EffectWrite, "v2", "v1")

	if got := toolNamed(t, curator, twoVersions); got.Stale || got.Effect != domain.EffectWrite {
		t.Errorf("tool = %+v, want write for both versions", got)
	}
}

func TestClassify_anotherDecisionOnOneVersion_sendsTheOtherBackToReview(t *testing.T) {
	curator := admin.NewCurator(testdb.Isolated(t))
	answersTwoVersions(t, curator)
	ruleOn(t, curator, domain.EffectWrite, "v1")
	ruleOn(t, curator, domain.EffectRead, "v2")

	if r := rulingInForce(t, curator); r.Judged("v1") {
		t.Errorf("ruling = %+v: v1 was ruled write and would now run as read", r)
	}
}

// A worker that is gone offers nothing: its version must not hold the tool.
func TestTools_theWorkerHoldingTheOtherVersionIsGone_isNotAwaitingReview(t *testing.T) {
	pool := testdb.Isolated(t)
	curator := admin.NewCurator(pool)
	answersTwoVersions(t, curator)
	ruleOn(t, curator, domain.EffectRead, "v2")
	if _, err := pool.Exec(t.Context(),
		`update tool_offers set expires_at = now() - interval '1 second' where holder = 'w1'`); err != nil {
		t.Fatalf("expire: %v", err)
	}
	if got := toolNamed(t, curator, twoVersions); got.Stale || len(got.AlsoOffered) != 0 {
		t.Errorf("tool = %+v, want it running", got)
	}
}

// The upgrade itself reconnects every worker, so what the trail shows was
// approved has to stand before the first of them answers with it.
func TestMigration0132_approvalsInTheTrail_standWhenTheyDecidedTheSame(t *testing.T) {
	pool := testdb.Isolated(t)
	curator := admin.NewCurator(pool)
	ruleOn(t, curator, domain.EffectRead, "read-before-the-write")
	ruleOn(t, curator, domain.EffectWrite, "written")
	ruleOn(t, curator, domain.EffectRead, "v1")
	ruleOn(t, curator, domain.EffectRead, "v2")
	if _, err := pool.Exec(t.Context(),
		`update settings set value = value - 'also_judged' where kind = 'tool_classification'`); err != nil {
		t.Fatalf("as the previous release left it: %v", err)
	}
	sql, err := os.ReadFile("../ledger/sql/0132_tool_offers.sql")
	if err != nil {
		t.Fatalf("read the migration: %v", err)
	}
	for range 2 {
		if _, err := pool.Exec(t.Context(), string(sql)); err != nil {
			t.Fatalf("migrate: %v", err)
		}
	}
	if r := rulingInForce(t, curator); !slices.Equal(r.AlsoJudged, []string{"v1"}) {
		t.Errorf("also judged = %v, want v1 alone: the older read was followed by a write", r.AlsoJudged)
	}
}

/*
Two people rule on two versions of a tool nobody had ruled on, at once.

There is no row yet, so a row lock holds neither apart: both started from
nothing and the second to write dropped the first one's version. The hold is
an unfinished insert of that row, so each writer gets as far as its own code
lets it before either can write.
*/
func TestClassify_twoFirstRulingsAtOnce_keepBothVersions(t *testing.T) {
	// The package's own database, which the contention shares, so this clears
	// the rulings other tests left and its own.
	pool := testdb.Pool(t)
	forget := func() {
		if _, err := pool.Exec(context.WithoutCancel(t.Context()),
			`delete from settings where kind = 'tool_classification'`); err != nil {
			t.Errorf("forget the rulings: %v", err)
		}
	}
	forget()
	defer forget()
	contention := testdb.NewContention(t, 2)
	curator := admin.NewCurator(contention.Pool)
	first := func(digest string) func() error {
		return func() error {
			return curator.Classify(t.Context(), domain.Scope{}, domain.ToolClassification{
				Tool: twoVersions, Effect: domain.EffectRead, Digest: digest, By: "ana",
			})
		}
	}
	for _, err := range contention.Overlap(t, `
		insert into settings (scope_kind, company_id, area_id, kind, name, value, updated_by)
		values ('installation', '', '', 'tool_classification', $1, '{}', 'nobody')`,
		[]any{string(twoVersions)}, []func() error{first("v1"), first("v2")}) {
		if err != nil {
			t.Fatalf("Classify: %v", err)
		}
	}
	if r := rulingInForce(t, curator); !r.Judged("v1") || !r.Judged("v2") {
		t.Errorf("ruling = %+v, want both versions judged", r)
	}
}
