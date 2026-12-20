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
		{"the installation's curator: every run", asInstallation(domain.RoleCurator), 2, []string{"billing", "triage"}},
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

	_, items := withheldFor(t, store, asInstallation(domain.RoleCurator))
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

	_, items := withheldFor(t, store, asInstallation(domain.RoleCurator))
	if len(items) != 1 || len(items[0].Agents) != 10 || items[0].AgentCount != 12 || items[0].Runs != 12 {
		t.Errorf("items = %+v, want 10 agents listed of 12, and 12 runs", items)
	}
}

// Governing the catalogue is not reading other companies' runs: a curator at
// the platform's administration classifies every tool, and counts only the
// runs of the scopes they hold tool:classify in, as anyone else does.
func TestListWithheldTools_thePlatformsCurator_countsNoRunOutsideTheirScopes(t *testing.T) {
	t.Parallel()
	store := ledger.NewMemory()
	withheldIn(t, store, "run-cx", cx, "triage", withheldNow.Add(-time.Hour))

	code, items := withheldFor(t, store, as(domain.RoleCurator))
	if code != "200" || len(items) != 0 {
		t.Errorf("%s %+v, want 200 and no run of acme's", code, items)
	}
}

// The count never names a run its reader could not list: for every grant, the
// runs behind the panel's figure are among the runs the run listing shows.
func TestListWithheldTools_neverCountsARunTheReaderCannotList(t *testing.T) {
	t.Parallel()
	store := ledger.NewMemory()
	withheldIn(t, store, "run-1", cx, "triage", withheldNow.Add(-time.Hour))
	srv := NewServer(store, "test").WithClock(fixedAt{t: withheldNow})
	for _, one := range []struct {
		name   string
		caller context.Context
	}{
		{"installation", asInstallation(domain.RoleCurator)},
		{"platform administration", as(domain.RoleCurator)},
		{"another company", grantedAt(domain.RoleCurator, domain.Scope{Company: "default"})},
		{"the run's company", grantedAt(domain.RoleCurator, acmeOnly)},
		{"the run's area", grantedAt(domain.RoleCurator, cx)},
		{"a sibling area", grantedAt(domain.RoleCurator, finance)},
	} {
		list, err := srv.ListRuns(one.caller, openapi.ListRunsRequestObject{})
		if err != nil {
			t.Fatalf("%s: ListRuns: %v", one.name, err)
		}
		listed := int64(len(list.(openapi.ListRuns200JSONResponse).Items))
		_, items := withheldFor(t, store, one.caller)
		var counted int64
		for _, item := range items {
			counted += item.Runs
		}
		if counted != listed {
			t.Errorf("%s: counted %d runs, the listing shows %d", one.name, counted, listed)
		}
	}
}
