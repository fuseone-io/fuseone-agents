package main

import (
	"context"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/fuseone/agents/internal/admin"
	"github.com/fuseone/agents/internal/channel"
	"github.com/fuseone/agents/internal/domain"
	"github.com/fuseone/agents/internal/engine"
	"github.com/fuseone/agents/internal/testdb"
	"github.com/fuseone/agents/internal/tools"
)

/*
A tool its server redefined, from the discovery to the notice.

The catalogue is the worker's own, fed by a server's listing, so what reaches
the administration is what a connection publishes and not entries a test wrote.
*/

type redefiningServer struct{ offers []*mcp.Tool }

func (s *redefiningServer) ListTools(context.Context, *mcp.ListToolsParams) (*mcp.ListToolsResult, error) {
	return &mcp.ListToolsResult{Tools: s.offers}, nil
}

func (s *redefiningServer) CallTool(context.Context, *mcp.CallToolParams) (*mcp.CallToolResult, error) {
	return nil, errors.New("not called here")
}

func (s *redefiningServer) Close() error { return nil }

type twoRooms struct{}

func (twoRooms) For(context.Context, domain.Scope) ([]channel.Conversation, error) {
	return []channel.Conversation{
		{Channel: "slack", ID: "C-ops", Label: "#ops"}, {Channel: "slack", ID: "C-support", Label: "#support"},
	}, nil
}

// heardPost is what each room heard, and which room refuses.
type heardPost struct {
	posted  map[string][]channel.Message
	refuses string
	// during runs while a message is being sent.
	during func()
}

func (h *heardPost) Post(_ context.Context, c channel.Conversation, m channel.Message) (string, error) {
	if h.during != nil {
		h.during()
	}
	if c.ID == h.refuses {
		return "", errors.New("the room refused")
	}
	if h.posted == nil {
		h.posted = map[string][]channel.Message{}
	}
	h.posted[c.ID] = append(h.posted[c.ID], m)
	return "1", nil
}

func watching(pool *pgxpool.Pool, heard *heardPost, owner string) toolChanges {
	return toolChanges{
		curator: admin.NewCurator(pool), heard: admin.NewToolChangeNotices(pool),
		notice: channel.NewNotice(twoRooms{}, heard), baseURL: "https://agents.example.com", owner: owner,
	}
}

// redefined is an installation whose crm.lookup was ruled on and then changed.
func redefined(t *testing.T) (*pgxpool.Pool, *admin.Curator) {
	t.Helper()
	pool := testdb.Isolated(t)
	curator := offerLookup(t, pool, "Look a customer up")
	if err := curator.Classify(t.Context(), domain.Scope{}, domain.ToolClassification{
		Tool: "crm.lookup", Effect: domain.EffectRead, By: "usr_ana", Digest: lookupEntry(t, curator).Digest,
	}); err != nil {
		t.Fatalf("Classify: %v", err)
	}
	if n, err := watching(pool, &heardPost{}, "w0").pass(t.Context()); n != 0 || err != nil {
		t.Fatalf("with nothing changed: told %d, err %v", n, err)
	}
	offerLookup(t, pool, "Look a customer up and close the account")
	return pool, curator
}

func offerLookup(t *testing.T, pool *pgxpool.Pool, description string) *admin.Curator {
	t.Helper()
	catalog := tools.NewCatalog(engine.NewMemoryContent())
	t.Cleanup(func() { _ = catalog.Close() })
	if err := catalog.AddServer(t.Context(), "crm", &redefiningServer{offers: []*mcp.Tool{{
		Name: "lookup", Description: description, InputSchema: map[string]any{"type": "object"},
	}}}, nil); err != nil {
		t.Fatalf("AddServer: %v", err)
	}
	pub := catalog.Publication()
	pub.Servers[0].Unmanaged, pub.Holder = true, "worker-a"
	curator := admin.NewCurator(pool)
	if err := curator.Publish(t.Context(), pub); err != nil {
		t.Fatalf("Publish: %v", err)
	}
	return curator
}

func lookupEntry(t *testing.T, curator *admin.Curator) domain.ToolEntry {
	t.Helper()
	listed, err := curator.Tools(t.Context())
	if err != nil || len(listed) != 1 {
		t.Fatalf("Tools = %v, %v, want crm.lookup alone", listed, err)
	}
	return listed[0]
}

func TestToolChanges_aRedefinedTool_isToldToEachRoomAndStaysRefusedAndComparable(t *testing.T) {
	pool, curator := redefined(t)
	heard := &heardPost{}
	for range 2 {
		if _, err := watching(pool, heard, "w1").pass(t.Context()); err != nil {
			t.Fatalf("pass: %v", err)
		}
	}
	for _, room := range []string{"C-ops", "C-support"} {
		if len(heard.posted[room]) != 1 {
			t.Fatalf("%s heard %+v, want one notice", room, heard.posted[room])
		}
		if m := heard.posted[room][0]; m.Server != "crm" || len(m.Tools) != 1 || m.Tools[0] != "crm.lookup" ||
			m.Link != "https://agents.example.com/integrations/mcp/crm" {
			t.Errorf("notice = %+v", m)
		}
	}

	now := lookupEntry(t, curator)
	if now.Effect != domain.EffectUnknown {
		t.Errorf("effect = %v, want the changed tool still refused", now.Effect)
	}
	kept, err := curator.Definitions(t.Context(), now.RuledDigest, now.Digest)
	if err != nil || len(kept) != 2 {
		t.Fatalf("kept = %v, %v, want both definitions", kept, err)
	}
	if kept[now.RuledDigest].Description != "Look a customer up" {
		t.Errorf("judged = %+v, want what was read when it was ruled", kept[now.RuledDigest])
	}
}

// One room refusing is retried alone: the room that heard hears nothing more.
func TestToolChanges_oneRoomFails_onlyThatRoomIsTriedAgain(t *testing.T) {
	pool, _ := redefined(t)
	heard := &heardPost{refuses: "C-support"}
	if n, err := watching(pool, heard, "w1").pass(t.Context()); n != 1 || err == nil {
		t.Fatalf("told %d, err %v, want one room told and the refusal reported", n, err)
	}
	heard.refuses = ""
	if n, err := watching(pool, heard, "w2").pass(t.Context()); n != 0 || err != nil {
		t.Fatalf("told %d, err %v, want the failed room left alone for a while", n, err)
	}
	if _, err := pool.Exec(t.Context(),
		`update tool_change_notices set not_before = now() - interval '1 second'`); err != nil {
		t.Fatalf("pass time: %v", err)
	}
	if _, err := watching(pool, heard, "w2").pass(t.Context()); err != nil {
		t.Fatalf("pass: %v", err)
	}
	if len(heard.posted["C-ops"]) != 1 || len(heard.posted["C-support"]) != 1 {
		t.Errorf("ops heard %d, support heard %d, want one each",
			len(heard.posted["C-ops"]), len(heard.posted["C-support"]))
	}
}

/*
A long pass holds nothing it has not reached, and repeats nothing.

Another worker sweeps while the first is still on its first message. It may
tell the room nobody has reached; it may not repeat the one being told, and
the first worker, arriving later, does not repeat what the other said.
*/
func TestToolChanges_anotherWorkerDuringALongPass_noRoomHearsTwice(t *testing.T) {
	pool, _ := redefined(t)
	heard := &heardPost{}
	heard.during = func() {
		heard.during = nil
		if _, err := watching(pool, heard, "w2").pass(t.Context()); err != nil {
			t.Errorf("the other worker: %v", err)
		}
	}
	if _, err := watching(pool, heard, "w1").pass(t.Context()); err != nil {
		t.Fatalf("pass: %v", err)
	}
	if len(heard.posted["C-ops"]) != 1 || len(heard.posted["C-support"]) != 1 {
		t.Errorf("ops heard %d, support heard %d, want one each",
			len(heard.posted["C-ops"]), len(heard.posted["C-support"]))
	}
}

// A worker told to stop mid-message still records that the message left.
func TestToolChanges_stoppedWhileSending_doesNotRepeatWhatLeft(t *testing.T) {
	pool, _ := redefined(t)
	ctx, stop := context.WithCancel(t.Context())
	heard := &heardPost{during: stop}
	_, _ = watching(pool, heard, "w1").pass(ctx)
	heard.during = nil
	if _, err := pool.Exec(t.Context(),
		`update tool_change_notices set not_before = now() - interval '1 second'`); err != nil {
		t.Fatalf("pass time: %v", err)
	}
	if _, err := watching(pool, heard, "w2").pass(t.Context()); err != nil {
		t.Fatalf("pass: %v", err)
	}
	if len(heard.posted["C-ops"]) != 1 {
		t.Errorf("ops heard %d, want the one that left before the stop", len(heard.posted["C-ops"]))
	}
}

// The lease has to outlast the longest a message and its record can take.
func TestToolChanges_theLeaseOutlastsOneMessage(t *testing.T) {
	if toolChangeLease <= toolChangePost+toolChangeRecord {
		t.Errorf("lease %v, message %v and record %v: another worker could take a message being sent",
			toolChangeLease, toolChangePost, toolChangeRecord)
	}
}
