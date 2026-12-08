package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/fuseone/agents/internal/auth"
	"github.com/fuseone/agents/internal/channel/slack"
	"github.com/fuseone/agents/internal/domain"
	"github.com/fuseone/agents/internal/ledger"
	"github.com/fuseone/agents/internal/testdb"
)

/*
A person presses Approve on a card an area's Socket Mode connection posted,
from the administrator's request to the sealed step.

The connection and the binding are written through the API, the run waits in
the Postgres ledger, and the press goes through the receiver the worker builds
for the session with the decisions the worker builds. Each piece was correct on
its own before this, and a socket connection still had no way to decide: the
receiver dropped the press and the driver offered no button.
*/
func TestSlackSocket_aPressOnAnAreasConnection_decidesTheRunAsThePerson(t *testing.T) {
	pool := testdb.Pool(t)
	w := channelWorldWithPeople(t, pool)
	clean := `delete from settings where kind = 'channel_identity'; delete from settings where kind in ('channel_conversation', 'channel')`
	if _, err := pool.Exec(t.Context(), clean); err != nil {
		t.Fatalf("clean: %v", err)
	}
	t.Cleanup(func() { _, _ = pool.Exec(context.Background(), clean) })

	approver := personWith(t, auth.NewPostgres(pool), "journey-press",
		domain.Grant{Scope: journeyCX, Role: domain.RoleApprover})
	const conn = "/admin/channels/cx-press-slack"
	if got := w.call(t, etagCall{method: http.MethodPut, path: conn, at: journeyCX, body: map[string]any{
		"scopeKind": "area", "company": "acme", "area": "cx",
		"kind": "slack", "deliveryMode": "socket", "token": "xoxb-cx", "appToken": "xapp-cx",
	}}); got.Code != http.StatusNoContent {
		t.Fatalf("PUT the connection = %d: %s", got.Code, got.Body)
	}
	if got := w.call(t, etagCall{method: http.MethodPut, path: conn + "/identities/U-press", at: journeyCX,
		body: map[string]any{"principal": approver}}); got.Code != http.StatusNoContent {
		t.Fatalf("bind the approver = %d: %s", got.Code, got.Body)
	}

	store := ledger.NewPostgres(pool)
	run := domain.RunID(fmt.Sprintf("run_socket_press_%d", time.Now().UnixNano()))
	parkInLedger(t, store, run, journeyCX)

	manager := &slackSocketManager{
		settings: w.store, running: map[string]runningSlackSocket{},
		decisions: socketDecisions(store, pool, w.store),
	}
	target, ok := manager.target(t.Context(), slackSocketCandidate{name: "cx-press-slack"})
	if !ok {
		t.Fatal("the socket sweep did not find the area's connection")
	}
	ack, err := manager.receiverFor(target).Handle(t.Context(), socketPress(run, 2))
	if err != nil || string(ack) != `{"envelope_id":"env-journey"}` {
		t.Fatalf("Handle = %s, %v; want the press acknowledged", ack, err)
	}

	steps, err := store.Read(t.Context(), run, domain.FirstSeq)
	if err != nil {
		t.Fatalf("read the run: %v", err)
	}
	last := steps[len(steps)-1]
	var decided domain.ApprovalDecidedPayload
	_ = json.Unmarshal(last.Payload, &decided)
	if last.Kind != domain.StepApprovalDecided || !decided.Approved || string(decided.By) != approver {
		t.Fatalf("last step = %s %+v; want the approval sealed as the bound person", last.Kind, decided)
	}
}

func parkInLedger(t *testing.T, store *ledger.Postgres, run domain.RunID, scope domain.Scope) {
	t.Helper()
	for _, step := range []domain.Step{
		{RunID: run, Kind: domain.StepRunStarted, At: time.Now(),
			Scope: scope, AgentID: "triage", VersionID: "v1"},
		{RunID: run, Kind: domain.StepApprovalRequested, At: time.Now(),
			Scope: scope, AgentID: "triage", VersionID: "v1",
			Payload: []byte(`{"tool":"crm.reply","rule":"write"}`)},
	} {
		if _, err := store.Append(t.Context(), step); err != nil {
			t.Fatalf("park: %v", err)
		}
	}
}

func socketPress(run domain.RunID, atSeq int64) []byte {
	value := slack.Decision(run, atSeq, true)
	raw, _ := json.Marshal(map[string]any{
		"type": "interactive", "envelope_id": "env-journey",
		"payload": map[string]any{
			"type":    "block_actions",
			"user":    map[string]any{"id": "U-press"},
			"channel": map[string]any{"id": "C-cx", "name": "cx"},
			"actions": []any{map[string]any{"type": "button", "action_id": value, "value": value}},
		},
	})
	return raw
}
