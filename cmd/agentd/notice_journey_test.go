package main

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/fuseone/agents/internal/channel"
	"github.com/fuseone/agents/internal/domain"
	"github.com/fuseone/agents/internal/engine"
	"github.com/fuseone/agents/internal/gate"
	"github.com/fuseone/agents/internal/httpapi/openapi"
	"github.com/fuseone/agents/internal/memory"
	"github.com/fuseone/agents/internal/spec"
	"github.com/fuseone/agents/internal/tools"
	"github.com/fuseone/agents/internal/trigger"
)

/*
An agent notice, from the entries the worker uses (NT-022).

A room opts in to notices through the real API. A Copilot run tainted by an
untrusted read is opened by the worker's own opener, which seals the room; the
engine runs over the worker's own Gate and platform layers, with a tool server
below them; the worker's own sweep posts what was queued. The notice is queued
without a mandate or a person, the ordinary write after it still parks, and the
post reaches only the room, at its top level, under the platform's header.
*/
func TestNoticeJourney_aCopilotRunNotifiesTheRoom_andAnOrdinaryWriteStillParks(t *testing.T) {
	rig := newInheritRig(t, nil)
	agent := domain.AgentID(fmt.Sprintf("notice-%d", time.Now().UnixNano()))
	rig.publish(t, openapi.AgentDefinition{Name: string(agent), Tools: &[]string{"crm.lookup", string(domain.ToolNotify)}})

	world := readBackWorldOn(t, rig.pool)
	connection := "/admin/channels/" + string(agent)
	world.removeAtTheEnd(t, connection)
	world.put(t, connection, map[string]any{"kind": "slack", "token": "notice-journey-bot-secret"})
	world.put(t, connection+"/conversations/C0SECOPS", map[string]any{
		"company": "acme", "area": "factory", "label": "#sec-ops", "mode": "announce",
		"wants": []string{"notice"}, "allowedMentions": []map[string]any{{"id": "S0123ABCDEF", "label": "csirt"}},
	})

	content := engine.NewMemoryContent()
	p := &workerParts{
		store: rig.store, registry: spec.NewRegistry(rig.pool), configPool: rig.pool, settings: world.store,
		content: content, memory: memory.NewMemory(), catalog: tools.NewCatalog(content),
	}
	opened, err := p.opener().Open(t.Context(), trigger.Request{
		Agent: agent, IdemKey: "notice-journey-" + string(agent), Trigger: "channel",
		Labels: domain.NewLabels(domain.LabelUntrusted),
	})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	room := sealedRoomOf(t, rig.store, opened.RunID)

	github := &fakeGitHub{t: t, answer: `{"id":"9"}`, content: content}
	deps := p.deps(gate.New(), nil)
	layer := p.platformLayers(github, github, nil)
	deps.Tools, deps.Catalog, deps.Schemas, deps.Connections = layer, layer, nil, nil
	deps.Planner = &journeyPlanner{proposals: []engine.Proposal{
		{Tool: domain.ToolNotify, Args: mustJSONBytes(t, map[string]string{
			"destination": room.Name, "text": "Two IPs blocked. {{mention:S0123ABCDEF}} please review.",
		})},
		{Tool: createPullRequest, Args: []byte(`{"title":"fix"}`)},
	}}
	j := journey{runner: engine.NewRunner(deps), store: rig.store, content: content, scope: opened.Scope}
	j.advance(t, engine.Start{
		RunID: opened.RunID, Scope: opened.Scope, AgentID: agent, VersionID: "v1",
		Pack:   gate.NewPack(domain.ToolNotify, createPullRequest),
		Budget: domain.Budget{Micros: 1_000_000, ToolCalls: 20, Steps: 50}, Stage: domain.StageCopilot,
	}, 2)

	requireNoticeQueuedThenWriteParked(t, rig.store, opened.RunID)
	if len(github.asked) != 0 {
		t.Fatalf("the tool server was asked %v; the notice is the platform's and the write is parked", github.asked)
	}

	slack := &journeySlack{}
	if n, err := p.noticeSweeper(slack, "https://fuse.example").Sweep(t.Context(), 10); n != 1 || err != nil {
		t.Fatalf("Sweep = %d, %v; want the notice posted", n, err)
	}
	got := slack.sent[0]
	if got.room.Channel != string(agent) || got.room.ID != "C0SECOPS" || got.room.Thread != "" ||
		len(got.room.AllowedMentions) != 1 || got.msg.Event != channel.EventNotice ||
		got.msg.NoticeText != "Two IPs blocked. {{mention:S0123ABCDEF}} please review." {
		t.Fatalf("posted %+v to %+v; want the words at the top of the opted-in room", got.msg, got.room)
	}
}

func sealedRoomOf(t *testing.T, store Store, run domain.RunID) domain.NoticeDestination {
	t.Helper()
	steps, err := store.Read(context.Background(), run, domain.FirstSeq)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	var started domain.RunStartedPayload
	if err := json.Unmarshal(steps[0].Payload, &started); err != nil {
		t.Fatal(err)
	}
	if len(started.NoticeDestinations) != 1 || started.NoticeDestinations[0].Name != "#sec-ops" {
		t.Fatalf("sealed %+v, want the opted-in room", started.NoticeDestinations)
	}
	return started.NoticeDestinations[0]
}

// requireNoticeQueuedThenWriteParked reads the trail: the notice allowed by
// its declaration and answered queued, then the ordinary write asking a person.
func requireNoticeQueuedThenWriteParked(t *testing.T, store Store, run domain.RunID) {
	t.Helper()
	steps, err := store.Read(context.Background(), run, domain.FirstSeq)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	var kinds []domain.StepKind
	var decisions []domain.GateDecidedPayload
	for _, st := range steps {
		kinds = append(kinds, st.Kind)
		if st.Kind == domain.StepGateDecided {
			var d domain.GateDecidedPayload
			if err := json.Unmarshal(st.Payload, &d); err != nil {
				t.Fatal(err)
			}
			decisions = append(decisions, d)
		}
	}
	if len(decisions) != 2 || decisions[0].Verdict != domain.VerdictAllow || decisions[0].Guarded != domain.ToolNotify ||
		decisions[1].Verdict != domain.VerdictRequireApproval || decisions[1].Guarded != "" {
		t.Fatalf("decisions = %+v; want the notice allowed as guarded, then the write asking", decisions)
	}
	if kinds[len(kinds)-1] != domain.StepApprovalRequested || !slices.Contains(kinds, domain.StepToolReturned) {
		t.Fatalf("trail = %v; want the notice returned and the write waiting on a person", kinds)
	}
}

type journeySlack struct {
	mu   sync.Mutex
	sent []struct {
		room channel.Conversation
		msg  channel.Message
	}
}

func (s *journeySlack) Post(_ context.Context, c channel.Conversation, m channel.Message) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sent = append(s.sent, struct {
		room channel.Conversation
		msg  channel.Message
	}{c, m})
	return "1700000000.000100", nil
}
