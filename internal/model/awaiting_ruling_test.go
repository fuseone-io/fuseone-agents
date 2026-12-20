package model_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/fuseone/agents/internal/domain"
	"github.com/fuseone/agents/internal/model"
)

// A tool waiting for a ruling is describable: the catalogue has its schema.
// NT-023 withholds it anyway, so the request must leave it out without taking
// that for the catalogue moving under the engine, and the model must be told
// who can bring it back.

func recordingServer(t *testing.T, reply string) *capture {
	t.Helper()
	c := &capture{}
	c.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		c.record(body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, reply)
	}))
	t.Cleanup(c.server.Close)
	return c
}

func TestPlan_aToolAwaitingARuling_isLeftOutOfTheRequestAndNamed(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		kind  model.Kind
		reply string
		model string
	}{
		{model.KindAnthropic, anthropicToolUse, "claude-opus-5"},
		{model.KindOpenAICompatible, openAIToolCall, "gpt-x"},
	} {
		t.Run(string(tc.kind), func(t *testing.T) {
			t.Parallel()
			c := recordingServer(t, tc.reply)
			p := plannerFor(t, tc.kind, c.server.URL, model.Config{Model: tc.model})
			in := input()
			in.AwaitingRuling = []domain.ToolID{"crm.lookup"}

			if _, err := p.Plan(context.Background(), in); err != nil {
				t.Fatalf("Plan: %v; a describable tool held back is not a catalogue race", err)
			}

			body := c.all()[0]
			tools, _ := json.Marshal(body["tools"])
			if strings.Contains(string(tools), "lookup") {
				t.Errorf("the withheld tool was described to the model: %s", tools)
			}
			whole, _ := json.Marshal(body)
			if !strings.Contains(string(whole), "crm.lookup") ||
				!strings.Contains(string(whole), "Waiting for an administrator to classify") {
				t.Errorf("the request does not name the tool awaiting a ruling: %s", whole)
			}
		})
	}
}

func TestAnthropic_theAwaitingRulingNote_staysOutOfTheCachedPrefix(t *testing.T) {
	t.Parallel()
	c := recordingServer(t, anthropicToolUse)
	p := plannerFor(t, model.KindAnthropic, c.server.URL, model.Config{Model: "claude-opus-5"})
	in := input()
	in.AwaitingRuling = []domain.ToolID{"crm.lookup"}

	if _, err := p.Plan(context.Background(), in); err != nil {
		t.Fatalf("Plan: %v", err)
	}

	// A ruling changes the set mid-run; a copy frozen into the cached system
	// prefix would keep saying the tool is held back after it is offered.
	system, _ := json.Marshal(c.all()[0]["system"])
	if strings.Contains(string(system), "classify") {
		t.Errorf("the note leaked into the cached system prefix: %s", system)
	}
}

func TestPlan_theMeasuredPrompt_leavesOutAToolAwaitingARuling(t *testing.T) {
	t.Parallel()
	c := recordingServer(t, anthropicToolUse)
	p := plannerFor(t, model.KindAnthropic, c.server.URL, model.Config{Model: "claude-opus-5"})

	offered, err := p.Plan(context.Background(), input())
	if err != nil {
		t.Fatalf("Plan: %v", err)
	}
	in := input()
	in.AwaitingRuling = []domain.ToolID{"crm.lookup"}
	withheld, err := p.Plan(context.Background(), in)
	if err != nil {
		t.Fatalf("Plan: %v", err)
	}

	// The breakdown is what FinOps reads as the prompt's composition; a
	// schema the model never saw is not part of it.
	if withheld.Prompt.ToolSchemas >= offered.Prompt.ToolSchemas {
		t.Errorf("tool schema bytes = %d withheld vs %d offered; the withheld schema was counted",
			withheld.Prompt.ToolSchemas, offered.Prompt.ToolSchemas)
	}
}
