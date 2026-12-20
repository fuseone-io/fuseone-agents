package admin_test

import (
	"context"
	"testing"

	"github.com/fuseone/agents/internal/admin"
	"github.com/fuseone/agents/internal/domain"
)

func hintsOf(t *testing.T, curator *admin.Curator, id domain.ToolID) domain.ToolHints {
	t.Helper()
	entries, err := curator.Tools(context.Background())
	if err != nil {
		t.Fatalf("Tools: %v", err)
	}
	for _, e := range entries {
		if e.ID == id {
			return e.Hints
		}
	}
	t.Fatalf("%s is not listed", id)
	return domain.ToolHints{}
}

// What a server says about its tool reaches the console with the tool, so it
// can be offered as a suggestion (NT-024).
func TestPublish_carriesTheServersHintsToTheConsole(t *testing.T) {
	curator, pool := catalogueOf(t)
	g := configure(t, pool, "hinted", true)
	no := false
	pub := discovered("hinted", g, "hinted.lookup")
	pub.Entries[0].Hints = domain.ToolHints{ReadOnly: true, Destructive: &no}

	publish(t, curator, pub)

	got := hintsOf(t, curator, "hinted.lookup")
	if !got.ReadOnly || got.Destructive == nil || *got.Destructive {
		t.Errorf("hints = %+v, want read-only and not destructive", got)
	}
}

// A row an older worker wrote has no hints, and reads as a server that said
// nothing rather than failing to decode.
func TestTools_aRowWithoutHints_readsAsNothingStated(t *testing.T) {
	curator, pool := catalogueOf(t)
	g := configure(t, pool, "older", true)
	publish(t, curator, discovered("older", g, "older.lookup"))
	if _, err := pool.Exec(context.Background(), `
		update settings set value = value - 'hints'
		where kind = 'tool' and name = 'older.lookup'`); err != nil {
		t.Fatalf("strip hints: %v", err)
	}

	if got := hintsOf(t, curator, "older.lookup"); got != (domain.ToolHints{}) {
		t.Errorf("hints = %+v, want none", got)
	}
}
