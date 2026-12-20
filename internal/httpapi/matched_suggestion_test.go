package httpapi

import (
	"encoding/json"
	"testing"

	"github.com/fuseone/agents/internal/domain"
	"github.com/fuseone/agents/internal/httpapi/openapi"
	"github.com/fuseone/agents/internal/known"
)

/*
A ruling records which suggestion it matched (NT-024), derived by the server
when it is made: the shipped catalogue's, or else the server's own hints. It
records a coincidence, not an acceptance, and the client cannot claim it.
*/

// oneSuggestion is a shipped catalogue holding a single suggestion.
type oneSuggestion struct {
	server, remote string
	found          known.Suggestion
}

func (o oneSuggestion) Suggest(server, remote string) (known.Suggestion, bool) {
	return o.found, server == o.server && remote == o.remote
}

func (o oneSuggestion) All() []known.Entry { return nil }

// trailOf is what the stored ruling and its event say it matched.
func (w classifyWorld) trailOf(t *testing.T, tool string) (stored, event string) {
	t.Helper()
	if err := w.pool.QueryRow(t.Context(), `
		select coalesce(value->>'matched_suggestion', '') from settings
		where kind = 'tool_classification' and name = $1`, tool).Scan(&stored); err != nil {
		t.Fatalf("read the ruling: %v", err)
	}
	if err := w.pool.QueryRow(t.Context(), `
		select coalesce(detail->>'matched_suggestion', '') from admin_events
		where action = 'tool.classified' and target = $1
		order by event_id desc limit 1`, tool).Scan(&event); err != nil {
		t.Fatalf("read the event: %v", err)
	}
	return stored, event
}

// says publishes what the tool's server states about it.
func (w classifyWorld) says(t *testing.T, tool string, hints string) {
	t.Helper()
	if _, err := w.pool.Exec(t.Context(), `
		update settings set value = value || jsonb_build_object('hints', $2::jsonb)
		where kind = 'tool' and name = $1`, tool, hints); err != nil {
		t.Fatalf("publish the hints: %v", err)
	}
}

func (w classifyWorld) rulePlatform(t *testing.T, tool string, effect openapi.Effect, untrusted bool) {
	t.Helper()
	req := classifyAt("", tool, effect)
	req.Body.Untrusted = &untrusted
	resp, err := w.api.ClassifyTool(as(domain.RoleCurator), req)
	if err != nil {
		t.Fatalf("ClassifyTool: %v", err)
	}
	if got, _ := classifyStatus(t, resp); got != "204" {
		t.Fatalf("ruling = %s, want 204", got)
	}
}

func TestClassifyTool_equalToTheSuggestionInForce_recordsItsSource(t *testing.T) {
	w := newClassifyWorld(t)
	w.api.WithKnown(oneSuggestion{server: "github", remote: "search", found: known.Suggestion{Effect: "read"}})
	w.says(t, "github.search", `{"destructive": true}`)
	w.says(t, "cx-jira.search", `{"readOnly": true}`)

	w.rulePlatform(t, "github.search", openapi.EffectRead, true)
	w.rulePlatform(t, "cx-jira.search", openapi.EffectRead, true)

	// The catalogue is the suggestion in force where it has one, whatever
	// the server says: there the hints are not offered at all.
	for tool, want := range map[string]string{"github.search": "known", "cx-jira.search": "server_hints"} {
		if stored, event := w.trailOf(t, tool); stored != want || event != want {
			t.Errorf("%s: ruling %q, event %q, want %q", tool, stored, event, want)
		}
	}
}

func TestClassifyTool_differentFromTheSuggestion_recordsNothing(t *testing.T) {
	w := newClassifyWorld(t)
	w.says(t, "cx-jira.search", `{"readOnly": true}`)
	w.says(t, "fin-jira.search", `{"readOnly": true}`)

	w.rulePlatform(t, "cx-jira.search", openapi.EffectWrite, true)
	// The server's word is always untrusted, so a trusted read is not it.
	w.rulePlatform(t, "fin-jira.search", openapi.EffectRead, false)

	for _, tool := range []string{"cx-jira.search", "fin-jira.search"} {
		if stored, event := w.trailOf(t, tool); stored != "" || event != "" {
			t.Errorf("%s: ruling %q, event %q, want nothing", tool, stored, event)
		}
	}
}

// The field is the server's to derive. A body that names it carries nothing
// the handler reads, so a differing ruling records no match.
func TestClassifyTool_aClientNamingTheMatch_cannotSetIt(t *testing.T) {
	w := newClassifyWorld(t)
	w.says(t, "cx-jira.search", `{"readOnly": true}`)
	var body openapi.ClassifyToolJSONRequestBody
	if err := json.Unmarshal([]byte(`{"effect":"write","untrusted":true,"matchedSuggestion":"server_hints","matched_suggestion":"known"}`), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	resp, err := w.api.ClassifyTool(as(domain.RoleCurator), openapi.ClassifyToolRequestObject{ToolId: "cx-jira.search", Body: &body})
	if err != nil {
		t.Fatalf("ClassifyTool: %v", err)
	}
	if got, _ := classifyStatus(t, resp); got != "204" {
		t.Fatalf("ruling = %s, want 204", got)
	}
	if stored, event := w.trailOf(t, "cx-jira.search"); stored != "" || event != "" {
		t.Errorf("ruling %q, event %q, want nothing", stored, event)
	}
}

func TestClassifyTools_aBatch_recordsEachRulingsMatch(t *testing.T) {
	w := newClassifyWorld(t)
	w.says(t, "cx-jira.search", `{"readOnly": true}`)
	w.says(t, "fin-jira.search", `{"destructive": true}`)
	untrusted := true
	resp, err := w.api.ClassifyTools(as(domain.RoleCurator), openapi.ClassifyToolsRequestObject{
		Body: &openapi.ClassifyToolsJSONRequestBody{Rulings: []openapi.BatchRuling{
			{ToolId: "cx-jira.search", Effect: openapi.EffectRead, Untrusted: &untrusted},
			{ToolId: "fin-jira.search", Effect: openapi.EffectWrite, Untrusted: &untrusted},
		}},
	})
	if err != nil {
		t.Fatalf("ClassifyTools: %v", err)
	}
	if _, ok := resp.(openapi.ClassifyTools204Response); !ok {
		t.Fatalf("batch = %T, want 204", resp)
	}
	for tool, want := range map[string]string{"cx-jira.search": "server_hints", "fin-jira.search": ""} {
		if stored, event := w.trailOf(t, tool); stored != want || event != want {
			t.Errorf("%s: ruling %q, event %q, want %q", tool, stored, event, want)
		}
	}
}

// Where the catalogue has a suggestion the server's word is not offered, so a
// ruling that differs from the catalogue and equals the hints matched nothing.
func TestClassifyTool_differentFromTheCatalogue_neverFallsBackToTheHints(t *testing.T) {
	w := newClassifyWorld(t)
	w.api.WithKnown(oneSuggestion{server: "github", remote: "search", found: known.Suggestion{Effect: "write"}})
	w.says(t, "github.search", `{"readOnly": true}`)

	w.rulePlatform(t, "github.search", openapi.EffectRead, true)

	if stored, event := w.trailOf(t, "github.search"); stored != "" || event != "" {
		t.Errorf("ruling %q, event %q, want nothing", stored, event)
	}
}
