package ledger_test

import (
	"context"
	"testing"
	"time"

	"github.com/fuseone/agents/internal/domain"
)

// What the Curator's panel reads (NT-023): per tool, how many distinct real
// runs were planned without it because nobody had classified it, and whose
// agents those runs were. Counted from the trail, so the figure is what
// happened rather than what a counter remembered.

func TestWithheldToolsContract(t *testing.T) {
	base := time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC)

	planned := func(id domain.RunID, at time.Time, awaiting ...string) domain.Step {
		st := step(id, domain.StepPlanned)
		st.At = at
		st.Payload = mustJSON(t, domain.PlannedPayload{AwaitingRuling: awaiting})
		return st
	}
	withheld := func(t *testing.T, s Store, filter domain.RunFilter) map[domain.ToolID]domain.WithheldTool {
		t.Helper()
		got, err := s.WithheldTools(context.Background(), filter)
		if err != nil {
			t.Fatalf("WithheldTools: %v", err)
		}
		out := map[domain.ToolID]domain.WithheldTool{}
		for _, w := range got {
			out[w.Tool] = w
		}
		return out
	}

	run(t, "counts a run once however many plannings withheld the tool", func(t *testing.T, s Store) {
		mustAppend(t, s, startedAt("run-1", base))
		mustAppend(t, s, planned("run-1", base.Add(time.Second), "cloud.execute"))
		mustAppend(t, s, planned("run-1", base.Add(2*time.Second), "cloud.execute", "cloud.list"))
		mustAppend(t, s, startedAt("run-2", base))
		mustAppend(t, s, planned("run-2", base.Add(time.Second), "cloud.execute"))

		got := withheld(t, s, domain.RunFilter{})
		if got["cloud.execute"].Runs != 2 || got["cloud.list"].Runs != 1 {
			t.Errorf("withheld = %+v, want 2 runs for execute and 1 for list", got)
		}
		if agents := got["cloud.execute"].Agents; len(agents) != 1 || agents[0] != "triage" {
			t.Errorf("agents = %v, want the agent those runs belong to", agents)
		}
	})

	run(t, "says nothing about tools no planning withheld", func(t *testing.T, s Store) {
		mustAppend(t, s, startedAt("run-1", base))
		mustAppend(t, s, planned("run-1", base.Add(time.Second)))

		if got := withheld(t, s, domain.RunFilter{}); len(got) != 0 {
			t.Errorf("withheld = %+v, want nothing", got)
		}
	})

	run(t, "counts only runs inside the reader's scopes", func(t *testing.T, s Store) {
		mustAppend(t, s, startedAt("run-cx", base))
		mustAppend(t, s, planned("run-cx", base.Add(time.Second), "cloud.execute"))
		theirs := startedAt("run-mkt", base)
		theirs.Scope = domain.Scope{Company: "acme", Area: "marketing"}
		mustAppend(t, s, theirs)
		their := planned("run-mkt", base.Add(time.Second), "cloud.execute")
		their.Scope = theirs.Scope
		mustAppend(t, s, their)

		got := withheld(t, s, domain.RunFilter{Scopes: []domain.Scope{{Company: "acme", Area: "cx"}}})
		if got["cloud.execute"].Runs != 1 {
			t.Errorf("runs = %d, want only the run in cx", got["cloud.execute"].Runs)
		}
	})

	run(t, "reads only plannings inside the window", func(t *testing.T, s Store) {
		mustAppend(t, s, startedAt("run-old", base))
		mustAppend(t, s, planned("run-old", base.Add(time.Second), "cloud.execute"))
		mustAppend(t, s, startedAt("run-new", base.Add(time.Hour)))
		mustAppend(t, s, planned("run-new", base.Add(time.Hour+time.Second), "cloud.execute"))

		got := withheld(t, s, domain.RunFilter{Since: base.Add(time.Minute)})
		if got["cloud.execute"].Runs != 1 {
			t.Errorf("runs = %d, want only the planning after since", got["cloud.execute"].Runs)
		}
	})

	run(t, "leaves simulated runs out", func(t *testing.T, s Store) {
		// A rehearsal of a draft is not work the tool held back.
		sim := startedAt("run-sim", base)
		sim.IdemKey = "run-sim"
		sim.Payload = mustJSON(t, domain.RunStartedPayload{Trigger: "simulation", Simulated: true, Simulation: "sim-a"})
		mustAppend(t, s, sim)
		mustAppend(t, s, planned("run-sim", base.Add(time.Second), "cloud.execute"))

		if got := withheld(t, s, domain.RunFilter{}); len(got) != 0 {
			t.Errorf("withheld = %+v, want simulated runs left out", got)
		}
	})
}
