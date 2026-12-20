package slack_test

import (
	"strings"
	"testing"

	"github.com/fuseone/agents/internal/channel"
	"github.com/fuseone/agents/internal/channel/slack"
	"github.com/fuseone/agents/internal/domain"
)

/*
A notice a policy sent to a person is approved where its room is shown
(NT-022): the card says which tool is waiting, keeps refusing, and sends
approving to the run, whose page shows the connection and conversation the
notice is bound to. A card cannot show that binding without repeating what
the run is for to everybody in the room.
*/
func TestPost_aNoticeWaitingForApproval_refusesHereAndApprovesOnTheRun(t *testing.T) {
	t.Parallel()
	server, sent := recording(t)
	m := parked()
	m.Tool = string(domain.ToolNotify)

	if _, err := slack.New("test").WithEndpointBase(server.URL).Decidable().
		Post(t.Context(), channel.Conversation{ID: "C-review"}, m); err != nil {
		t.Fatalf("Post: %v", err)
	}
	if strings.Contains(*sent, slack.Decision("run-1", 12, true)) {
		t.Errorf("the card offers to approve a notice whose room it does not show: %s", *sent)
	}
	if !strings.Contains(*sent, slack.Decision("run-1", 12, false)) {
		t.Errorf("the card no longer offers to refuse: %s", *sent)
	}
	if !strings.Contains(*sent, "Approve on the run") {
		t.Errorf("the card does not send approving to the run: %s", *sent)
	}
}
