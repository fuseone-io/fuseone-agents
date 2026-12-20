package httpapi

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/fuseone/agents/internal/domain"
	"github.com/fuseone/agents/internal/httpapi/openapi"
	"github.com/fuseone/agents/internal/ledger"
	"github.com/fuseone/agents/internal/spec"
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

	// An agent granted the tool: only its runs are sealed with rooms.
	agents := triggerable(t)
	agents.versions[0].Tools = []domain.ToolID{domain.ToolNotify}
	resp, err := NewServer(store, "test").WithAgents(agents).WithNoticeRooms(noticeRooms{room}).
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

type askedRooms struct {
	noticeRooms
	asked *[]string
}

func (a askedRooms) NoticeDestinations(ctx context.Context, scope domain.Scope, agent domain.AgentID) ([]domain.NoticeDestination, error) {
	*a.asked = append(*a.asked, string(scope.Company)+"/"+string(scope.Area)+"/"+string(agent))
	return a.noticeRooms.NoticeDestinations(ctx, scope, agent)
}

// Studio reads the rooms a run would be offered, by name only, and a scope
// the caller cannot read answers nothing rather than another area's rooms.
func TestListNoticeDestinations_namesTheRoomsOfAReadableScopeOnly(t *testing.T) {
	t.Parallel()
	var asked []string
	rooms := askedRooms{noticeRooms{{Name: "#sec-ops", Channel: "slack-main", Conversation: "C0OPS"}}, &asked}
	server := NewServer(ledger.NewMemory(), "test").WithNoticeRooms(rooms)
	agent := "fraud-sentinel"

	resp, err := server.ListNoticeDestinations(inArea("cx", domain.RoleAuthor), openapi.ListNoticeDestinationsRequestObject{
		Params: openapi.ListNoticeDestinationsParams{Company: "acme", Area: "cx", Agent: &agent},
	})
	got, ok := resp.(openapi.ListNoticeDestinations200JSONResponse)
	if err != nil || !ok || len(got.Destinations) != 1 || got.Destinations[0].Name != "#sec-ops" {
		t.Fatalf("ListNoticeDestinations = %+v, %v; want the room by name", resp, err)
	}
	if len(asked) != 1 || asked[0] != "acme/cx/fraud-sentinel" {
		t.Fatalf("asked %v, want the scope and agent named", asked)
	}

	resp, err = server.ListNoticeDestinations(inArea("cx", domain.RoleAuthor), openapi.ListNoticeDestinationsRequestObject{
		Params: openapi.ListNoticeDestinationsParams{Company: "acme", Area: "finance"},
	})
	got, ok = resp.(openapi.ListNoticeDestinations200JSONResponse)
	if err != nil || !ok || len(got.Destinations) != 0 || len(asked) != 1 {
		t.Fatalf("another area = %+v, %v (asked %v); want nothing, unasked", resp, err, asked)
	}
}

// A room that only takes notices starts nothing, so the agent bound to it
// need not be one a conversation can start: a scheduled reporter is the
// agent such a room is for (NT-022). It must still be published there.
func TestPutConversation_aNoticeRoomBoundToAScheduledAgent_isSaved(t *testing.T) {
	t.Parallel()
	agents := &fakeAgents{published: []domain.AgentSummary{{
		ID: "reporter", Scope: domain.Scope{Company: "acme", Area: "ops"}, Started: true,
		Triggers: []domain.AgentTrigger{{Type: spec.TriggerCron}}, Tools: []domain.ToolID{domain.ToolNotify},
	}}}
	server := NewServer(ledger.NewMemory(), "test").WithChannels(&channelSpy{}, nil).WithAgents(agents)
	mode := openapi.Announce
	saving := func(agent string) openapi.PutConversationResponseObject {
		req := mentionsConversation(agent)
		req.Body.Mode = &mode
		req.Body.Wants = &[]openapi.PutConversationJSONBodyWants{"notice"}
		resp, err := server.PutConversation(as(domain.RoleCurator), req)
		if err != nil {
			t.Fatalf("PutConversation: %v", err)
		}
		return resp
	}

	if resp, ok := saving("reporter").(openapi.PutConversation204Response); !ok {
		t.Fatalf("response = %+v, want the room saved", resp)
	}
	if _, ok := saving("ghost").(openapi.PutConversation400ApplicationProblemPlusJSONResponse); !ok {
		t.Fatal("an agent nobody published in the scope was accepted")
	}
}
