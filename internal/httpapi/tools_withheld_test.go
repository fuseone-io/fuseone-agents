package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/fuseone/agents/internal/domain"
	"github.com/fuseone/agents/internal/httpapi/openapi"
	"github.com/fuseone/agents/internal/ledger"
)

/*
What the Curator's panel counts beside each tool waiting for a ruling (NT-023):
the distinct runs whose planning withheld it in the last 30 days, within the
scopes the reader classifies in.
*/

var withheldNow = time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)

// withheldIn records a run in scope, by agent, whose planning withheld tool at.
func withheldIn(t *testing.T, store *ledger.Memory, run string, scope domain.Scope, agent string, at time.Time) {
	t.Helper()
	planned, err := json.Marshal(domain.PlannedPayload{AwaitingRuling: []string{"cloud.execute"}})
	if err != nil {
		t.Fatal(err)
	}
	for _, kind := range []domain.StepKind{domain.StepRunStarted, domain.StepPlanned} {
		st := domain.Step{RunID: domain.RunID(run), Kind: kind, Scope: scope,
			AgentID: domain.AgentID(agent), VersionID: "v1", At: at}
		if kind == domain.StepPlanned {
			st.Payload = planned
		}
		if _, err := store.Append(context.Background(), st); err != nil {
			t.Fatalf("Append: %v", err)
		}
	}
}

func withheldFor(t *testing.T, store *ledger.Memory, caller context.Context) (string, []openapi.WithheldTool) {
	t.Helper()
	resp, err := NewServer(store, "test").WithClock(fixedAt{t: withheldNow}).
		ListWithheldTools(caller, openapi.ListWithheldToolsRequestObject{})
	if err != nil {
		t.Fatalf("ListWithheldTools: %v", err)
	}
	switch r := resp.(type) {
	case openapi.ListWithheldTools200JSONResponse:
		if !r.Since.Equal(withheldNow.Add(-30 * 24 * time.Hour)) {
			t.Errorf("since = %s, want 30 days before now", r.Since)
		}
		return "200", r.Items
	case openapi.ListWithheldTools403ApplicationProblemPlusJSONResponse:
		return "403", nil
	}
	t.Fatalf("ListWithheldTools = %T", resp)
	return "", nil
}

func TestListWithheldTools_countsRunsInTheScopesTheReaderClassifies(t *testing.T) {
	t.Parallel()
	store := ledger.NewMemory()
	fin := domain.Scope{Company: "acme", Area: "fin"}
	withheldIn(t, store, "run-cx", cx, "triage", withheldNow.Add(-time.Hour))
	withheldIn(t, store, "run-fin", fin, "billing", withheldNow.Add(-time.Hour))

	for _, one := range []struct {
		name   string
		caller context.Context
		runs   int64
		agents []string
	}{
		{"the platform's curator: every run", as(domain.RoleCurator), 2, []string{"billing", "triage"}},
		{"a company's curator: its areas' runs", grantedAt(domain.RoleCurator, acmeOnly), 2, []string{"billing", "triage"}},
		{"an area's curator: its own area's runs", grantedAt(domain.RoleCurator, cx), 1, []string{"triage"}},
	} {
		code, items := withheldFor(t, store, one.caller)
		if code != "200" || len(items) != 1 || items[0].Runs != one.runs ||
			fmt.Sprint(items[0].Agents) != fmt.Sprint(one.agents) {
			t.Errorf("%s: %s %+v, want %d runs by %v", one.name, code, items, one.runs, one.agents)
		}
	}
}

func TestListWithheldTools_aReaderWhoClassifiesNowhere_isRefused(t *testing.T) {
	t.Parallel()
	if code, _ := withheldFor(t, ledger.NewMemory(), grantedAt(domain.RoleAuthor, cx)); code != "403" {
		t.Errorf("an author = %s, want 403", code)
	}
}

func TestListWithheldTools_readsOnlyTheLast30Days(t *testing.T) {
	t.Parallel()
	store := ledger.NewMemory()
	withheldIn(t, store, "run-old", cx, "triage", withheldNow.Add(-31*24*time.Hour))
	withheldIn(t, store, "run-new", cx, "triage", withheldNow.Add(-time.Hour))

	_, items := withheldFor(t, store, as(domain.RoleCurator))
	if len(items) != 1 || items[0].Runs != 1 {
		t.Errorf("items = %+v, want only the recent run", items)
	}
}

func TestListWithheldTools_listsAtMostTenAgentsAndSaysHowManyInAll(t *testing.T) {
	t.Parallel()
	store := ledger.NewMemory()
	for i := range 12 {
		withheldIn(t, store, fmt.Sprintf("run-%02d", i), cx, fmt.Sprintf("agent-%02d", i), withheldNow.Add(-time.Hour))
	}

	_, items := withheldFor(t, store, as(domain.RoleCurator))
	if len(items) != 1 || len(items[0].Agents) != 10 || items[0].AgentCount != 12 || items[0].Runs != 12 {
		t.Errorf("items = %+v, want 10 agents listed of 12, and 12 runs", items)
	}
}
