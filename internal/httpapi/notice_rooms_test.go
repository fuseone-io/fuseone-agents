package httpapi

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/fuseone/agents/internal/domain"
	"github.com/fuseone/agents/internal/httpapi/openapi"
	"github.com/fuseone/agents/internal/ledger"
)

type noticeRooms []domain.NoticeDestination

func (n noticeRooms) NoticeDestinations(context.Context, domain.Scope, domain.AgentID) ([]domain.NoticeDestination, error) {
	return n, nil
}

// A run started from the console is sealed with the rooms it may notify, the
// same as one a schedule or a conversation opens (NT-022).
func TestStartRun_sealsTheRoomsTheRunMayNotify(t *testing.T) {
	t.Parallel()
	store := ledger.NewMemory()
	room := domain.NoticeDestination{Name: "#sec-ops", Channel: "slack-main", Conversation: "C0OPS"}

	resp, err := NewServer(store, "test").WithAgents(triggerable(t)).WithNoticeRooms(noticeRooms{room}).
		StartRun(inArea("cx", domain.RoleAuthor), startRequest("intent-notice"))
	if err != nil {
		t.Fatalf("StartRun: %v", err)
	}
	opened, ok := resp.(openapi.StartRun201JSONResponse)
	if !ok {
		t.Fatalf("response = %T, want the opened run", resp)
	}
	steps, err := store.Read(t.Context(), domain.RunID(opened.RunId), domain.FirstSeq)
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	var started domain.RunStartedPayload
	if err := json.Unmarshal(steps[0].Payload, &started); err != nil {
		t.Fatal(err)
	}
	if len(started.NoticeDestinations) != 1 || started.NoticeDestinations[0] != room {
		t.Fatalf("destinations = %+v, want the room", started.NoticeDestinations)
	}
}
