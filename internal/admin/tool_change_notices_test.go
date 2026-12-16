package admin_test

import (
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/fuseone/agents/internal/admin"
	"github.com/fuseone/agents/internal/domain"
	"github.com/fuseone/agents/internal/testdb"
)

var (
	ops     = admin.Room{Channel: "slack", ID: "C-ops"}
	support = admin.Room{Channel: "slack", ID: "C-support"}
)

func noticesWorld(t *testing.T) (*pgxpool.Pool, *admin.ToolChangeNotices) {
	t.Helper()
	pool := testdb.Isolated(t)
	return pool, admin.NewToolChangeNotices(pool)
}

func change(tool domain.ToolID, ruled, offered string) admin.ToolChange {
	return admin.ToolChange{Tool: tool, Ruled: ruled, Offered: offered}
}

func reserve(t *testing.T, n *admin.ToolChangeNotices, room admin.Room, owner string, changes ...admin.ToolChange) []admin.ToolChange {
	t.Helper()
	owed, err := n.Reserve(t.Context(), room, changes, owner, time.Minute)
	if err != nil {
		t.Fatalf("Reserve: %v", err)
	}
	return owed
}

func passTime(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	if _, err := pool.Exec(t.Context(),
		`update tool_change_notices set not_before = now() - interval '1 second'`); err != nil {
		t.Fatalf("pass time: %v", err)
	}
}

// One conversation hearing settles it for that conversation alone, for good.
func TestToolChangeNotices_sentToOneRoom_isOwedOnlyToTheOther(t *testing.T) {
	pool, notices := noticesWorld(t)
	moved := change("crm.lookup", "v1", "v2")
	if err := notices.Sent(t.Context(), ops, reserve(t, notices, ops, "w1", moved)); err != nil {
		t.Fatalf("Sent: %v", err)
	}
	if err := notices.Retry(t.Context(), support, reserve(t, notices, support, "w1", moved), "w1", 0); err != nil {
		t.Fatalf("Retry: %v", err)
	}
	passTime(t, pool)

	if owed := reserve(t, notices, ops, "w2", moved); len(owed) != 0 {
		t.Errorf("ops is owed %v again, want nothing: it heard", owed)
	}
	if owed := reserve(t, notices, support, "w2", moved); len(owed) != 1 {
		t.Errorf("support is owed %v, want the notice it refused", owed)
	}
}

// While one worker sends, no other may; a worker that died gives it up.
func TestToolChangeNotices_reserved_isNobodyElsesUntilTheLeaseRunsOut(t *testing.T) {
	pool, notices := noticesWorld(t)
	moved := change("crm.lookup", "v1", "v2")
	reserve(t, notices, ops, "w1", moved)
	if owed := reserve(t, notices, ops, "w2", moved); len(owed) != 0 {
		t.Errorf("w2 took %v while w1 was sending it", owed)
	}
	passTime(t, pool)
	if owed := reserve(t, notices, ops, "w2", moved); len(owed) != 1 {
		t.Errorf("w2 took %v, want what w1 never finished", owed)
	}
	// Late, and no longer its own: it must not cut short w2's reservation.
	if err := notices.Retry(t.Context(), ops, []admin.ToolChange{moved}, "w1", -time.Minute); err != nil {
		t.Fatalf("Retry: %v", err)
	}
	if owed := reserve(t, notices, ops, "w3", moved); len(owed) != 0 {
		t.Errorf("w3 took %v from under w2", owed)
	}
}

// Workers on the same sweep get one message between them, whole.
func TestToolChangeNotices_workersAtOnce_oneTakesEveryToolOfTheServer(t *testing.T) {
	_, notices := noticesWorld(t)
	moved := []admin.ToolChange{change("crm.a", "1", "2"), change("crm.b", "1", "2"), change("crm.c", "1", "2")}
	reversed := slices.Clone(moved)
	slices.Reverse(reversed)

	taken := make([][]admin.ToolChange, 8)
	errs := make([]error, len(taken))
	var wg sync.WaitGroup
	for i := range taken {
		wg.Go(func() {
			asked := moved
			if i%2 == 1 {
				asked = reversed
			}
			taken[i], errs[i] = notices.Reserve(t.Context(), ops, asked, string(rune('a'+i)), time.Minute)
		})
	}
	wg.Wait()
	winners := 0
	for i := range taken {
		if errs[i] != nil {
			t.Fatalf("Reserve: %v", errs[i])
		}
		if len(taken[i]) == 0 {
			continue
		}
		winners++
		if len(taken[i]) != len(moved) {
			t.Errorf("a worker took %v, want the whole server's", taken[i])
		}
	}
	if winners != 1 {
		t.Errorf("%d workers took the notice, want one", winners)
	}
}

// The next change of a tool is a new one to hear about, beside what was heard.
func TestToolChangeNotices_aNewChange_isOwedAlone(t *testing.T) {
	_, notices := noticesWorld(t)
	first := change("crm.lookup", "v1", "v2")
	if err := notices.Sent(t.Context(), ops, reserve(t, notices, ops, "w1", first)); err != nil {
		t.Fatalf("Sent: %v", err)
	}
	second := change("crm.close", "v1", "v2")
	if owed := reserve(t, notices, ops, "w1", first, second); !slices.Equal(owed, []admin.ToolChange{second}) {
		t.Errorf("owed = %v, want only the new change", owed)
	}
}

// What is worth a notice: a ruling overtaken on a tool agents can have.
func TestChangedTools_groupsByServerWhatStopsAnAgent(t *testing.T) {
	area := domain.Scope{Company: "acme", Area: "cx"}
	got := admin.ChangedTools([]domain.ToolEntry{
		{ID: "crm.a", Server: "crm", Scope: area, Stale: true, OnSurface: true, RuledDigest: "1", Digest: "2"},
		{ID: "crm.fine", Server: "crm", Scope: area, OnSurface: true},
		{ID: "crm.off", Server: "crm", Scope: area, Stale: true},
		{ID: "wiki.b", Server: "wiki", Stale: true, OnSurface: true},
		{ID: "crm.z", Server: "crm", Scope: area, Stale: true, OnSurface: true},
	})
	if len(got) != 2 || got[0].Server != "crm" || got[0].Scope != area || len(got[0].Tools) != 2 || got[1].Server != "wiki" {
		t.Fatalf("changed = %+v, want crm's two tools and wiki's one", got)
	}
	if got[0].Tools[0] != change("crm.a", "1", "2") {
		t.Errorf("first = %+v", got[0].Tools[0])
	}
}
