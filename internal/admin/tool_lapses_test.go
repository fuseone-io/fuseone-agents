package admin_test

import (
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/fuseone/agents/internal/admin"
	"github.com/fuseone/agents/internal/domain"
)

func lapsesWorld(t *testing.T) (*pgxpool.Pool, *admin.Curator, *admin.ToolLapses) {
	t.Helper()
	pool := freshPool(t)
	if _, err := pool.Exec(t.Context(), `delete from tool_ruling_lapses`); err != nil {
		t.Fatalf("clear the lapses: %v", err)
	}
	return pool, admin.NewCurator(pool), admin.NewToolLapses(pool)
}

// observe is one pass: what the catalogue says now, then what is still untold.
func observe(t *testing.T, curator *admin.Curator, lapses *admin.ToolLapses, owner string) []admin.ServerLapse {
	t.Helper()
	listed, err := curator.Tools(t.Context())
	if err != nil {
		t.Fatalf("Tools: %v", err)
	}
	if err := lapses.Observe(t.Context(), listed); err != nil {
		t.Fatalf("Observe: %v", err)
	}
	claimed, err := lapses.Claim(t.Context(), owner, time.Minute)
	if err != nil {
		t.Fatalf("Claim: %v", err)
	}
	return claimed
}

func tell(t *testing.T, lapses *admin.ToolLapses, claimed []admin.ServerLapse, owner string) {
	t.Helper()
	for _, one := range claimed {
		if err := lapses.MarkAnnounced(t.Context(), one, owner, time.Now()); err != nil {
			t.Fatalf("MarkAnnounced: %v", err)
		}
	}
}

// One server's change is one thing to say, however many tools it touched, and
// it is said once.
func TestToolLapses_aServerThatChangedTwoTools_isOneNoticeOnce(t *testing.T) {
	_, curator, lapses := lapsesWorld(t)
	before := []domain.ToolEntry{
		definedTool("crm.a", "crm", "a1", "", `{}`), definedTool("crm.b", "crm", "b1", "", `{}`),
	}
	publish(t, curator, standalone(before))
	for _, e := range before {
		if err := curator.Classify(t.Context(), domain.Scope{}, domain.ToolClassification{
			Tool: e.ID, Effect: domain.EffectRead, By: "usr_ana", Digest: e.Digest,
		}); err != nil {
			t.Fatalf("Classify: %v", err)
		}
	}
	publish(t, curator, standalone([]domain.ToolEntry{
		definedTool("crm.a", "crm", "a2", "", `{}`), definedTool("crm.b", "crm", "b2", "", `{}`),
	}))

	claimed := observe(t, curator, lapses, "w1")
	if len(claimed) != 1 || claimed[0].Server != "crm" || len(claimed[0].Tools) != 2 {
		t.Fatalf("claimed = %+v, want crm with its two tools", claimed)
	}
	if claimed[0].Scope != (domain.Scope{Company: domain.Installation}) {
		t.Errorf("scope = %v, want where the server is", claimed[0].Scope)
	}
	if again := observe(t, curator, lapses, "w2"); len(again) != 0 {
		t.Errorf("another worker also claimed %+v", again)
	}
	tell(t, lapses, claimed, "w1")
	if again := observe(t, curator, lapses, "w2"); len(again) != 0 {
		t.Errorf("told twice about one change: %+v", again)
	}
}

// The next change of the same tool is a new one to hear about.
func TestToolLapses_aToolThatChangesAgainAfterBeingRuled_isToldAgain(t *testing.T) {
	_, curator, lapses := lapsesWorld(t)
	lapse(t, curator, "crm.lookup", "v1", "v2")
	tell(t, lapses, observe(t, curator, lapses, "w1"), "w1")

	lapse(t, curator, "crm.lookup", "v2", "v3")
	if claimed := observe(t, curator, lapses, "w1"); len(claimed) != 1 {
		t.Errorf("claimed = %+v, want the second change", claimed)
	}
}

// Ruled on before anybody was told, there is nothing left to say.
func TestToolLapses_aChangeSettledBeforeTheNotice_isNotAnnounced(t *testing.T) {
	_, curator, lapses := lapsesWorld(t)
	lapse(t, curator, "crm.lookup", "v1", "v2")
	listed, err := curator.Tools(t.Context())
	if err != nil {
		t.Fatalf("Tools: %v", err)
	}
	if err := lapses.Observe(t.Context(), listed); err != nil {
		t.Fatalf("Observe: %v", err)
	}
	if err := curator.Classify(t.Context(), domain.Scope{}, domain.ToolClassification{
		Tool: "crm.lookup", Effect: domain.EffectRead, By: "usr_ana", Digest: "v2",
	}); err != nil {
		t.Fatalf("Classify: %v", err)
	}
	if claimed := observe(t, curator, lapses, "w1"); len(claimed) != 0 {
		t.Errorf("claimed = %+v, want nothing: somebody already looked", claimed)
	}
}

// A tool nobody brought in is refused to everyone already; its change stops no
// agent. Nor does a tool nobody ever ruled on.
func TestToolLapses_aToolOffTheSurfaceOrNeverRuled_isNotAnnounced(t *testing.T) {
	_, curator, lapses := lapsesWorld(t)
	lapse(t, curator, "crm.lookup", "v1", "v2")
	off := definedTool("crm.lookup", "crm", "v2", "after", `{}`)
	off.OnSurface = false
	publish(t, curator, standalone([]domain.ToolEntry{off, definedTool("crm.new", "crm", "n1", "", `{}`)}))

	if claimed := observe(t, curator, lapses, "w1"); len(claimed) != 0 {
		t.Errorf("claimed = %+v, want nothing", claimed)
	}
}

// A worker that died holding the claim does not keep the notice from leaving,
// and one that lost it does not mark the other's work as done.
func TestToolLapses_anExpiredClaim_passesToAnotherWorkerAndTheFirstCannotFinishIt(t *testing.T) {
	pool, curator, lapses := lapsesWorld(t)
	lapse(t, curator, "crm.lookup", "v1", "v2")
	first := observe(t, curator, lapses, "w1")
	if _, err := pool.Exec(t.Context(),
		`update tool_ruling_lapses set lease_until = now() - interval '1 second'`); err != nil {
		t.Fatalf("expire: %v", err)
	}
	second := observe(t, curator, lapses, "w2")
	if len(first) != 1 || len(second) != 1 {
		t.Fatalf("first = %+v, second = %+v, want one each", first, second)
	}
	if err := lapses.MarkAnnounced(t.Context(), first[0], "w1", time.Now()); !errors.Is(err, admin.ErrLapseClaimLost) {
		t.Errorf("the worker that lost the claim: err = %v, want ErrLapseClaimLost", err)
	}
	tell(t, lapses, second, "w2")
}
