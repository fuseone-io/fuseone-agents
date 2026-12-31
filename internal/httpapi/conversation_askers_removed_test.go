package httpapi

import (
	"testing"

	"github.com/fuseone/agents/internal/domain"
	"github.com/fuseone/agents/internal/httpapi/openapi"
	"github.com/fuseone/agents/internal/ledger"
)

func mentionsWithAskers(askers []string) openapi.PutConversationRequestObject {
	mode := openapi.Mentions
	return openapi.PutConversationRequestObject{
		Name: "acme-slack", Conversation: "C-sec",
		Body: &openapi.PutConversationJSONRequestBody{
			Company: "acme", Area: ptr("ops"), Mode: &mode, Askers: &askers,
		},
	}
}

// A console from 0.172.0 still sends the list of who may ask. Saved without it and
// answered with success, the administrator believes the room restricted while anybody
// linked asks there.
func TestPutConversation_aListOfWhoMayAsk_isRefusedAndNothingSaved(t *testing.T) {
	t.Parallel()
	spy := &channelSpy{}
	s := NewServer(ledger.NewMemory(), "test").WithChannels(spy, nil)

	resp, err := s.PutConversation(as(domain.RoleCurator), mentionsWithAskers([]string{"usr_ana"}))
	if err != nil {
		t.Fatalf("PutConversation: %v", err)
	}
	if _, ok := resp.(openapi.PutConversation400ApplicationProblemPlusJSONResponse); !ok {
		t.Fatalf("response = %T, want the list refused", resp)
	}
	if spy.putConv.ID != "" {
		t.Fatalf("saved %+v, want nothing saved", spy.putConv)
	}
}

// An empty list asks for what this version does anyway: anybody linked may ask.
func TestPutConversation_anEmptyListOfWhoMayAsk_isSaved(t *testing.T) {
	t.Parallel()
	spy := &channelSpy{}
	s := NewServer(ledger.NewMemory(), "test").WithChannels(spy, nil)

	resp, err := s.PutConversation(as(domain.RoleCurator), mentionsWithAskers([]string{}))
	if err != nil {
		t.Fatalf("PutConversation: %v", err)
	}
	if _, ok := resp.(openapi.PutConversation204Response); !ok {
		t.Fatalf("response = %T, want saved", resp)
	}
}
