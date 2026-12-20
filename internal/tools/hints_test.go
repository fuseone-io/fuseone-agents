package tools_test

import (
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/fuseone/agents/internal/domain"
)

/*
A server's own hints travel with the tool and nothing rests on them (NT-024).

They are kept so the console can suggest a classification, published with the
tool, and refreshed whenever the server is asked again. They are not part of
the definition a ruling judges: a server changing what it says about a tool
leaves the ruling where a person put it.
*/

func published(t *testing.T, entries []domain.ToolEntry, id domain.ToolID) domain.ToolEntry {
	t.Helper()
	for _, e := range entries {
		if e.ID == id {
			return e
		}
	}
	t.Fatalf("%s is not published", id)
	return domain.ToolEntry{}
}

func TestDiscovery_keepsTheHintsTheServerStated(t *testing.T) {
	t.Parallel()
	no := false
	srv := noteServer()
	srv.list[0].Annotations = &mcp.ToolAnnotations{ReadOnlyHint: true, DestructiveHint: &no, Title: "Note"}

	c, _ := catalogWith(t, srv)

	got := published(t, c.Publication().Entries, "crm.note").Hints
	if !got.ReadOnly || got.Destructive == nil || *got.Destructive {
		t.Errorf("hints = %+v, want read-only and not destructive", got)
	}
}

func TestDiscovery_theHintsAreNotPartOfTheDigest(t *testing.T) {
	t.Parallel()
	yes := true
	plain, _ := catalogWith(t, noteServer())
	hinted := noteServer()
	hinted.list[0].Annotations = &mcp.ToolAnnotations{DestructiveHint: &yes}
	annotated, _ := catalogWith(t, hinted)

	a := published(t, plain.Publication().Entries, "crm.note").Digest
	b := published(t, annotated.Publication().Entries, "crm.note").Digest
	if a == "" || a != b {
		t.Errorf("digest %q without hints, %q with them: adding hints would stale every ruling", a, b)
	}
}

func TestRediscover_anUnchangedTool_takesItsNewHintsAndKeepsItsRuling(t *testing.T) {
	t.Parallel()
	srv := noteServer()
	srv.list[0].Annotations = &mcp.ToolAnnotations{ReadOnlyHint: true}
	c, _ := catalogWith(t, srv)
	if _, err := c.Sync(t.Context(), staticRulings{{Tool: "crm.note", Effect: domain.EffectWrite}}, domain.Scope{}); err != nil {
		t.Fatalf("Sync: %v", err)
	}

	yes := true
	srv.list[0].Annotations = &mcp.ToolAnnotations{DestructiveHint: &yes}
	if err := c.Rediscover(t.Context(), "crm", nil); err != nil {
		t.Fatalf("Rediscover: %v", err)
	}

	got := published(t, c.Publication().Entries, "crm.note")
	if got.Hints.ReadOnly || got.Hints.Destructive == nil || !*got.Hints.Destructive {
		t.Errorf("hints = %+v, want the server's new word: destructive", got.Hints)
	}
	if got.Effect != domain.EffectWrite {
		t.Errorf("effect = %v, want the ruling kept", got.Effect)
	}
}

func TestRediscover_hintsTheServerStoppedSending_areDropped(t *testing.T) {
	t.Parallel()
	srv := noteServer()
	srv.list[0].Annotations = &mcp.ToolAnnotations{ReadOnlyHint: true}
	c, _ := catalogWith(t, srv)

	srv.list[0].Annotations = nil
	if err := c.Rediscover(t.Context(), "crm", nil); err != nil {
		t.Fatalf("Rediscover: %v", err)
	}

	if got := published(t, c.Publication().Entries, "crm.note").Hints; got != (domain.ToolHints{}) {
		t.Errorf("hints = %+v, want none: the server no longer says anything", got)
	}
}
