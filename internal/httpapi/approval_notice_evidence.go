package httpapi

import (
	"context"
	"encoding/json"

	"github.com/fuseone/agents/internal/domain"
	"github.com/fuseone/agents/internal/engine"
	"github.com/fuseone/agents/internal/httpapi/openapi"
	"github.com/fuseone/agents/internal/notify"
)

/*
noticeEvidence is the room a notice waiting for a person is bound to (NT-022).

Nothing new is stored for it: the trail already holds both halves. The rooms
were sealed on the opening step, and the arguments the request recorded name
one of them. They are read back only if they are still the bytes the request
digested, and resolved by the same reading the tool and the approval binding
make, so the room shown is the room the decision releases a notice to. One
that cannot be shown cannot be approved; rejecting it stays possible.
*/
func (s *Server) noticeEvidence(
	ctx context.Context, state engine.State, steps []domain.Step, atSeq int64,
) (openapi.ApprovalEvidenceDetail, error) {
	if s.content == nil {
		return openapi.ApprovalEvidenceDetail{}, errApprovalEvidenceUnavailable
	}
	var request domain.ApprovalRequestedPayload
	for _, step := range steps {
		if step.Seq == atSeq && step.Kind == domain.StepApprovalRequested {
			if err := json.Unmarshal(step.Payload, &request); err != nil {
				return openapi.ApprovalEvidenceDetail{}, errApprovalEvidenceUnavailable
			}
		}
	}
	if request.ArgsRef == "" {
		return openapi.ApprovalEvidenceDetail{}, errApprovalEvidenceUnavailable
	}
	args, err := s.content.Get(ctx, request.ArgsRef)
	if err != nil || engine.ArgsDigest(args) != request.ArgsDigest {
		return openapi.ApprovalEvidenceDetail{}, errApprovalEvidenceUnavailable
	}
	room, ok := notify.BoundRoom(state.NoticeDestinations, args)
	if !ok {
		return openapi.ApprovalEvidenceDetail{}, errApprovalEvidenceUnavailable
	}
	return openapi.ApprovalEvidenceDetail{
		Kind: openapi.ApprovalEvidenceDetailKindNotice,
		Notice: &openapi.NoticeApprovalEvidence{
			Destination: room.Name, Connection: room.Channel, Conversation: room.Conversation,
		},
	}, nil
}
