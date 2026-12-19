package channel

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/fuseone/agents/internal/domain"
)

/*
Rooms an agent may notify (NT-022).

A conversation is a destination when it asked for notices by name, its scope
contains the run's scope, the connection that carries it is an enabled Slack
connection serving it, and any agent it is bound to is the run's. Each rule is
asked here and nowhere else: the run's sealed list, the check before queuing
and the check before every send all read this, so the three never disagree
about what a room is.

Stricter than announcements on one point. An announcement tolerates a
connection that is not stored yet, because delivery fails loudly on its own; a
notice is offered to the model as a place it can speak, and offering a room
whose connection is missing or switched off is offering a place that does not
exist.
*/
func (c *Configured) noticeRooms(ctx context.Context, scope domain.Scope, agent domain.AgentID) ([]Conversation, error) {
	stored, err := c.store.List(ctx, KindConversation)
	if err != nil {
		return nil, fmt.Errorf("channel: list conversations: %w", err)
	}
	serving, err := c.slackServing(ctx)
	if err != nil {
		return nil, err
	}
	var out []Conversation
	for _, s := range stored {
		var v conversationValue
		if !s.Enabled || !s.Scope.Contains(scope) || json.Unmarshal(s.Value, &v) != nil {
			continue
		}
		at, carried := serving[v.Channel]
		if !carried || !at.Contains(s.Scope) || !Wants(v.Wants, EventNotice) {
			continue
		}
		id, legible := ConversationIDOf(v.KeyVersion, v.Channel, s.Name)
		conv := Conversation{Channel: v.Channel, ID: id, Label: v.Label, Agent: v.Agent, AllowedMentions: v.AllowedMentions}
		if legible && conv.reportsAgent(agent) {
			out = append(out, conv)
		}
	}
	return out, nil
}

// slackServing is each enabled Slack connection and the scope it serves.
func (c *Configured) slackServing(ctx context.Context) (map[string]domain.Scope, error) {
	stored, err := c.store.List(ctx, KindChannel)
	if err != nil {
		return nil, fmt.Errorf("channel: list connections: %w", err)
	}
	out := map[string]domain.Scope{}
	for _, s := range stored {
		var conn Connection
		if !s.Enabled || json.Unmarshal(s.Value, &conn) != nil || conn.Kind != "slack" {
			continue
		}
		if at, known := ConnectionScope(s.ScopeKind, s.Scope); known {
			out[s.Name] = at
		}
	}
	return out, nil
}

// NoticeDestinations is the list sealed when a run starts: every room the run
// may notify, each under a name no other room in the list shares.
func (c *Configured) NoticeDestinations(
	ctx context.Context, scope domain.Scope, agent domain.AgentID,
) ([]domain.NoticeDestination, error) {
	rooms, err := c.noticeRooms(ctx, scope, agent)
	if err != nil {
		return nil, err
	}
	return namedDestinations(rooms), nil
}

/*
NoticeRoom answers whether a binding still qualifies, and the room as it is
configured now: its allowed mentions are read at send time, so a person added
to the list later never activates a marker an older notice carried.
*/
func (c *Configured) NoticeRoom(
	ctx context.Context, scope domain.Scope, agent domain.AgentID, binding domain.NoticeDestination,
) (Conversation, bool, error) {
	rooms, err := c.noticeRooms(ctx, scope, agent)
	if err != nil {
		return Conversation{}, false, err
	}
	for _, room := range rooms {
		if room.Channel == binding.Channel && room.ID == binding.Conversation {
			return room, true, nil
		}
	}
	return Conversation{}, false, nil
}

// namedDestinations names each room by its label, or by its conversation when
// nobody labelled it. A label two rooms share is told apart by connection and
// conversation, so a name the model picks never means two rooms.
func namedDestinations(rooms []Conversation) []domain.NoticeDestination {
	base := func(r Conversation) string {
		if label := strings.TrimSpace(r.Label); label != "" {
			return label
		}
		return r.ID
	}
	count := map[string]int{}
	for _, r := range rooms {
		count[base(r)]++
	}
	out := make([]domain.NoticeDestination, 0, len(rooms))
	for _, r := range rooms {
		name := base(r)
		if count[name] > 1 {
			name = fmt.Sprintf("%s (%s %s)", name, r.Channel, r.ID)
		}
		out = append(out, domain.NoticeDestination{Name: name, Channel: r.Channel, Conversation: r.ID})
	}
	slices.SortFunc(out, func(a, b domain.NoticeDestination) int { return strings.Compare(a.Name, b.Name) })
	return out
}
