package channel

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

// ErrAllowedMention is a list of allowed mentions nobody could act on.
var ErrAllowedMention = errors.New("channel: an allowed mention")

// MaxAllowedMentions keeps the list one a person can read.
const MaxAllowedMentions = 20

const maxMentionLabel = 80

/*
AllowedMention is one person or group an agent's answer may call in a
conversation.

A list and not a switch, because an agent reads text strangers wrote: with
mentions simply on, whoever gets a sentence into a log or an alert could have
the bot call anybody in the workspace. The whole channel (`@here` and the
like) is not a person or a group and cannot be listed.
*/
type AllowedMention struct {
	ID string `json:"id"`
	// Label is what people call it, for whoever reads the list.
	Label string `json:"label,omitempty"`
}

// mentionID is a Slack user (U, W) or user group (S).
var mentionID = regexp.MustCompile(`^[SUW][A-Z0-9]{5,30}$`)

// Group answers whether it is a user group rather than a person.
func (m AllowedMention) Group() bool { return strings.HasPrefix(m.ID, "S") }

// CheckAllowedMentions reads a list as somebody typed it, refusing what names
// nobody.
func CheckAllowedMentions(given []AllowedMention) ([]AllowedMention, error) {
	if len(given) > MaxAllowedMentions {
		return nil, fmt.Errorf("%w list holds at most %d", ErrAllowedMention, MaxAllowedMentions)
	}
	var out []AllowedMention
	for _, one := range given {
		one.ID, one.Label = strings.TrimSpace(one.ID), strings.TrimSpace(one.Label)
		switch {
		case !mentionID.MatchString(one.ID):
			return nil, fmt.Errorf("%w is a Slack user id (U…) or user group id (S…), not %q", ErrAllowedMention, one.ID)
		case utf8.RuneCountInString(one.Label) > maxMentionLabel:
			return nil, fmt.Errorf("%w name holds at most %d characters", ErrAllowedMention, maxMentionLabel)
		case slices.ContainsFunc(out, func(kept AllowedMention) bool { return kept.ID == one.ID }):
			return nil, fmt.Errorf("%w is listed twice: %s", ErrAllowedMention, one.ID)
		}
		out = append(out, one)
	}
	return out, nil
}

// SaysAnswers is whether an agent's words reach a conversation: in the thread
// that asked, announced when a run finishes, or as a notice the agent sent it.
func SaysAnswers(mode string, wants []Event) bool {
	return StartsFromMentions(mode) || StartsFromWatch(mode) ||
		Wants(wants, EventFinished) || Wants(wants, EventNotice)
}

/*
AllowedMentionsIn is who an answer said in the thread that asked may call.

Only a conversation that starts runs from what is asked in it: the reply to a
governed ticket takes the same road to Slack, its wording is a connector's,
and it calls nobody. One that cannot be told apart allows none either.
*/
func (c *Configured) AllowedMentionsIn(ctx context.Context, connection, id string) ([]AllowedMention, error) {
	stored, err := c.store.List(ctx, KindConversation)
	if err != nil {
		return nil, fmt.Errorf("channel: list conversations: %w", err)
	}
	connections, err := c.carriers(ctx)
	if err != nil {
		return nil, err
	}
	var found []conversationValue
	for _, s := range stored {
		var v conversationValue
		if !s.Enabled || json.Unmarshal(s.Value, &v) != nil || v.Channel != connection || !connections.carries(connection, s.Scope) {
			continue
		}
		if named, legible := ConversationIDOf(v.KeyVersion, v.Channel, s.Name); legible && named == id {
			found = append(found, v)
		}
	}
	if len(found) != 1 || !StartsFromMentions(found[0].Mode) && !StartsFromWatch(found[0].Mode) {
		return nil, nil
	}
	return found[0].AllowedMentions, nil
}
