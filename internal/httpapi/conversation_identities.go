package httpapi

import (
	"context"
	"fmt"

	"github.com/fuseone/agents/internal/admin"
	"github.com/fuseone/agents/internal/domain"
	"github.com/fuseone/agents/internal/httpapi/openapi"
)

/*
Bindings made inside one conversation.

They lend a person's authority to an account, as a binding on the connection
does, only narrower: so they are made and withdrawn behind the same door, judged
where the connection stands under its lock, by whoever may bind there.
*/

func (s *Server) BindConversationIdentity(
	ctx context.Context, req openapi.BindConversationIdentityRequestObject,
) (openapi.BindConversationIdentityResponseObject, error) {
	if resp := configuresSomewhere(ctx); resp != nil {
		return openapi.BindConversationIdentity403ApplicationProblemPlusJSONResponse{
			ForbiddenApplicationProblemPlusJSONResponse: *resp,
		}, nil
	}
	if s.channels == nil || req.Body == nil {
		return nil, errNoAdministration
	}
	var refused *openapi.ForbiddenApplicationProblemPlusJSONResponse
	allow, err := s.bindingAllowed(ctx, domain.UserID(req.Body.Principal), &refused)
	if err != nil {
		return nil, err
	}
	err = s.channels.BindInConversation(ctx, admin.ConversationIdentity{
		Channel: req.Name, Conversation: req.Conversation, Account: req.Account,
		Principal: domain.UserID(req.Body.Principal),
		Display:   s.displayOf(ctx, req.Body.Principal),
	}, callerOf(ctx), allow)
	if refused != nil {
		return openapi.BindConversationIdentity403ApplicationProblemPlusJSONResponse{ForbiddenApplicationProblemPlusJSONResponse: *refused}, nil
	}
	if err != nil {
		return openapi.BindConversationIdentity400ApplicationProblemPlusJSONResponse{
			BadRequestApplicationProblemPlusJSONResponse: openapi.BadRequestApplicationProblemPlusJSONResponse(
				invalid(err.Error())),
		}, nil
	}
	return openapi.BindConversationIdentity204Response{}, nil
}

func (s *Server) UnbindConversationIdentity(
	ctx context.Context, req openapi.UnbindConversationIdentityRequestObject,
) (openapi.UnbindConversationIdentityResponseObject, error) {
	if resp := configuresSomewhere(ctx); resp != nil {
		return openapi.UnbindConversationIdentity403ApplicationProblemPlusJSONResponse{
			ForbiddenApplicationProblemPlusJSONResponse: *resp,
		}, nil
	}
	if s.channels == nil {
		return nil, errNoAdministration
	}
	var refused *openapi.ForbiddenApplicationProblemPlusJSONResponse
	err := s.channels.UnbindInConversation(ctx, req.Name, req.Conversation, req.Account,
		callerOf(ctx), s.connectionRefused(ctx, &refused))
	if refused != nil {
		return openapi.UnbindConversationIdentity403ApplicationProblemPlusJSONResponse{ForbiddenApplicationProblemPlusJSONResponse: *refused}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("unbind in conversation: %w", err)
	}
	return openapi.UnbindConversationIdentity204Response{}, nil
}

// identitiesIn are the bindings made inside one conversation, for its row.
func identitiesIn(bound []admin.ChannelIdentity, channelName, conversation string) *[]openapi.ChannelIdentity {
	var out []openapi.ChannelIdentity
	for _, id := range bound {
		if id.Channel != channelName || id.Conversation != conversation || conversation == "" {
			continue
		}
		out = append(out, identityOut(id))
	}
	if len(out) == 0 {
		return nil
	}
	return &out
}
