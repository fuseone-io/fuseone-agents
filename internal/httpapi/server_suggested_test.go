package httpapi

import (
	"testing"

	"github.com/fuseone/agents/internal/domain"
	"github.com/fuseone/agents/internal/httpapi/openapi"
	"github.com/fuseone/agents/internal/known"
	"github.com/fuseone/agents/internal/ledger"
)

/*
A server's own hints are offered in their own field, never as the platform's
suggestion (NT-024).

`suggested` keeps meaning the catalogue the platform ships, which is what every
console released so far shows under "The platform suggests" and accepts in
bulk. A console from before `serverSuggested` never sees it, so it cannot
present a server's word as the platform's.
*/

func listedWith(t *testing.T, entries ...domain.ToolEntry) []openapi.Tool {
	t.Helper()
	shipped, err := known.Load()
	if err != nil {
		t.Fatalf("known: %v", err)
	}
	s := NewServer(ledger.NewMemory(), "test").
		WithAdministration(nil, &fakeTools{entries: entries}, nil).
		WithKnown(shipped)
	resp, err := s.ListTools(everywhere(domain.RoleCurator), openapi.ListToolsRequestObject{})
	if err != nil {
		t.Fatalf("ListTools: %v", err)
	}
	page, ok := resp.(openapi.ListTools200JSONResponse)
	if !ok {
		t.Fatalf("response = %T, want the catalogue", resp)
	}
	return page.Items
}

func TestListTools_aServerHint_isItsOwnSuggestionAlwaysUntrusted(t *testing.T) {
	t.Parallel()

	got := listedWith(t, domain.ToolEntry{
		ID: "acme.lookup", Server: "acme", Effect: domain.EffectUnknown,
		Hints: domain.ToolHints{ReadOnly: true},
	})[0]

	if got.Suggested != nil {
		t.Errorf("suggested = %+v: a server's word must never read as the platform's", got.Suggested)
	}
	s := got.ServerSuggested
	if s == nil {
		t.Fatal("no server suggestion reached the screen")
	}
	if s.Effect != openapi.EffectRead || s.Hint != openapi.ServerHintReadOnly || !s.Untrusted {
		t.Errorf("serverSuggested = %+v, want read, from readOnly, untrusted", *s)
	}
}

func TestListTools_theShippedCatalogue_winsOverTheServersHints(t *testing.T) {
	t.Parallel()

	got := listedWith(t, domain.ToolEntry{
		ID: "github.merge_pull_request", Server: "github", Effect: domain.EffectUnknown,
		Hints: domain.ToolHints{ReadOnly: true},
	})[0]

	if got.Suggested == nil || got.ServerSuggested != nil {
		t.Errorf("suggested = %v, serverSuggested = %v: want the catalogue alone", got.Suggested, got.ServerSuggested)
	}
}

func TestListTools_noServerSuggestion_withMoreThanOneDefinitionOrNothingStated(t *testing.T) {
	t.Parallel()

	// With two definitions on offer, the hints may describe the one the
	// dialog does not show, and a bulk ruling judges both.
	for name, entry := range map[string]domain.ToolEntry{
		"two definitions": {ID: "acme.lookup", Server: "acme", Hints: domain.ToolHints{ReadOnly: true}, AlsoOffered: []string{"other"}},
		"nothing stated":  {ID: "acme.lookup", Server: "acme"},
	} {
		if got := listedWith(t, entry)[0].ServerSuggested; got != nil {
			t.Errorf("%s: serverSuggested = %+v, want none", name, *got)
		}
	}
}

/*
A ruled tool whose server now says something stricter carries a note
(NT-024). It changes nothing else: the ruling stands, nothing goes stale, and
nothing is refused. Only with one definition on offer, as for the suggestion.
*/
func TestListTools_hintsStricterThanTheRuling_carryANoteAndChangeNothing(t *testing.T) {
	t.Parallel()

	destructive, notDestructive := true, false
	for name, tc := range map[string]struct {
		entry domain.ToolEntry
		note  bool
	}{
		"ruled read, the server says destructive": {domain.ToolEntry{
			Effect: domain.EffectRead, Hints: domain.ToolHints{Destructive: &destructive},
		}, true},
		"ruled write, the server says read-only": {domain.ToolEntry{
			Effect: domain.EffectWrite, Hints: domain.ToolHints{ReadOnly: true},
		}, false},
		"ruled write, the server says not destructive": {domain.ToolEntry{
			Effect: domain.EffectWrite, Hints: domain.ToolHints{Destructive: &notDestructive},
		}, false},
		"not ruled, the server says destructive": {domain.ToolEntry{
			Effect: domain.EffectUnknown, Hints: domain.ToolHints{Destructive: &destructive},
		}, false},
		"ruled read, destructive, two definitions": {domain.ToolEntry{
			Effect: domain.EffectRead, Hints: domain.ToolHints{Destructive: &destructive}, AlsoOffered: []string{"other"},
		}, false},
	} {
		entry := tc.entry
		entry.ID, entry.Server = "acme.lookup", "acme"
		got := listedWith(t, entry)[0]
		if (got.ServerDisagrees != nil) != tc.note {
			t.Errorf("%s: serverDisagrees = %+v, want a note %v", name, got.ServerDisagrees, tc.note)
		}
		if string(got.Effect) != entry.Effect.String() || deref(got.Stale) {
			t.Errorf("%s: effect %s stale %v: the note must change nothing", name, got.Effect, deref(got.Stale))
		}
	}
}
