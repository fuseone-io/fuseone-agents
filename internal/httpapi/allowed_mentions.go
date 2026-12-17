package httpapi

import (
	"github.com/fuseone/agents/internal/channel"
	"github.com/fuseone/agents/internal/httpapi/openapi"
)

// Whom an agent's answers may call in a conversation, in and out of the wire.

func allowedMentionsOf(given *[]openapi.AllowedMention) []channel.AllowedMention {
	if given == nil {
		return nil
	}
	out := make([]channel.AllowedMention, 0, len(*given))
	for _, one := range *given {
		out = append(out, channel.AllowedMention{ID: one.Id, Label: valueOr(one.Label)})
	}
	return out
}

// allowedMentionsOut leaves an empty list out, as the rest of a conversation
// leaves out what was not chosen.
func allowedMentionsOut(stored []channel.AllowedMention) *[]openapi.AllowedMention {
	if len(stored) == 0 {
		return nil
	}
	out := make([]openapi.AllowedMention, 0, len(stored))
	for _, one := range stored {
		item := openapi.AllowedMention{Id: one.ID}
		if one.Label != "" {
			item.Label = ptr(one.Label)
		}
		out = append(out, item)
	}
	return &out
}
