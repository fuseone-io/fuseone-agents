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

type everyRoom struct{}

func (everyRoom) For(context.Context, domain.Scope) ([]channel.Conversation, error) {
	return []channel.Conversation{{Channel: "slack", ID: "C07", Label: "#ops"}}, nil
}

type heardPost struct {
	posted  []channel.Message
	refuses bool
}

func (h *heardPost) Post(_ context.Context, _ channel.Conversation, m channel.Message) (string, error) {
	if h.refuses {
		return "", errors.New("the room refused")
	}
	h.posted = append(h.posted, m)
	return "1", nil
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

func TestToolLapses_aServerRedefinesARuledTool_peopleAreToldOnceAndCanReadTheChange(t *testing.T) {
	pool := testdb.Isolated(t)
	curator := offerLookup(t, pool, "Look a customer up")
	if err := curator.Classify(t.Context(), domain.Scope{}, domain.ToolClassification{
		Tool: "crm.lookup", Effect: domain.EffectRead, By: "usr_ana", Digest: lookupEntry(t, curator).Digest,
	}); err != nil {
		t.Fatalf("Classify: %v", err)
	}
	heard := &heardPost{refuses: true}
	notice := channel.NewNotice(everyRoom{}, heard)
	pass := func() error {
		_, err := announceToolLapses(t.Context(), pool, notice, "https://agents.example.com", "w1")
		return err
	}

	if err := pass(); err != nil || len(heard.posted) != 0 {
		t.Fatalf("with nothing changed: posted %v, err %v", heard.posted, err)
	}
	offerLookup(t, pool, "Look a customer up and close the account")

	// The room refuses: the notice is still owed.
	if err := pass(); err == nil {
		t.Fatal("a refused post was reported as sent")
	}
	if _, err := pool.Exec(t.Context(), `update tool_ruling_lapses set lease_until = now() - interval '1 second'`); err != nil {
		t.Fatalf("expire the claim: %v", err)
	}
	heard.refuses = false
	for range 2 {
		if err := pass(); err != nil {
			t.Fatalf("pass: %v", err)
		}
	}
	if len(heard.posted) != 1 {
		t.Fatalf("posted = %+v, want one notice", heard.posted)
	}
	if m := heard.posted[0]; m.Server != "crm" || len(m.Tools) != 1 || m.Tools[0] != "crm.lookup" ||
		m.Link != "https://agents.example.com/integrations/mcp/crm" {
		t.Errorf("notice = %+v", m)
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
