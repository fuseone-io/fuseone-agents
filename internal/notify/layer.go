package notify

import (
	"context"
	"fmt"

	"github.com/fuseone/agents/internal/channel"
	"github.com/fuseone/agents/internal/domain"
	"github.com/fuseone/agents/internal/engine"
)

// Rooms answers whether a sealed binding still qualifies as a destination,
// and the room as it is configured now.
type Rooms interface {
	NoticeRoom(ctx context.Context, scope domain.Scope, agent domain.AgentID, binding domain.NoticeDestination) (channel.Conversation, bool, error)
}

// Layer answers $fuseone.notify beside an existing tool layer and hands every
// other tool to the layer below.
type Layer struct {
	base    engine.Tools
	catalog engine.Catalog
	content engine.ContentStore
	queue   Queue
	rooms   Rooms
	metrics Metrics
}

// Metrics counts notices queued and refused, by code alone.
type Metrics interface {
	ChannelSweep(task, result string, items int)
	ChannelFailure(task, code string)
}

// WithMetrics wires the channel metrics the notice tool reports to.
func (l *Layer) WithMetrics(m Metrics) *Layer {
	l.metrics = m
	return l
}

func NewLayer(base engine.Tools, catalog engine.Catalog, content engine.ContentStore, queue Queue, rooms Rooms) *Layer {
	return &Layer{base: base, catalog: catalog, content: content, queue: queue, rooms: rooms}
}

func (l *Layer) Effect(id domain.ToolID) (domain.Effect, bool) {
	if id == domain.ToolNotify {
		return domain.EffectWrite, true
	}
	if l.catalog == nil {
		return domain.EffectUnknown, false
	}
	return l.catalog.Effect(id)
}

// Dedupe declares nothing for the notice: the queue already holds one entry
// per call, and two calls with the same words are two notices somebody meant.
func (l *Layer) Dedupe(id domain.ToolID) (domain.ToolDedupe, bool) {
	if id == domain.ToolNotify || l.catalog == nil {
		return domain.ToolDedupe{}, false
	}
	return l.catalog.Dedupe(id)
}

// Scope is the installation's for the notice: the platform's own tool, which
// every scope reaches. The room it reaches is judged by the tool itself.
func (l *Layer) Scope(id domain.ToolID) (domain.Scope, bool) {
	if id == domain.ToolNotify {
		return domain.Scope{Company: domain.Installation}, true
	}
	if l.catalog == nil {
		return domain.Scope{}, false
	}
	return l.catalog.Scope(id)
}

func (l *Layer) Reach(id domain.ToolID) (domain.ToolReach, bool) {
	if id == domain.ToolNotify {
		return domain.ReachOf(domain.Scope{Company: domain.Installation}), true
	}
	if l.catalog == nil {
		return domain.ToolReach{}, false
	}
	return engine.ReachThrough(l.catalog, id)
}

func (l *Layer) Schema(id domain.ToolID) (string, string, map[string]any, bool) {
	if id == domain.ToolNotify {
		return string(id), toolDescription, toolSchema(), true
	}
	if schemas, ok := l.catalog.(engine.Schemas); ok {
		return schemas.Schema(id)
	}
	return "", "", nil, false
}

func (l *Layer) ApprovalEvidence(ctx context.Context, call engine.Call) (domain.ApprovalEvidence, error) {
	if call.Tool == domain.ToolNotify {
		return domain.ApprovalEvidence{}, nil
	}
	if provider, ok := l.base.(engine.ApprovalEvidencer); ok {
		return provider.ApprovalEvidence(ctx, call)
	}
	return domain.ApprovalEvidence{}, nil
}

/*
ApprovalBinding is the room a notice is bound to, when a policy sends one to a
person. The name the model wrote is resolved against the sealed list, so the
approval is about a connection and a conversation, and a decision about one
room never releases a notice to another.
*/
func (l *Layer) ApprovalBinding(call engine.Call) string {
	if call.Tool == domain.ToolNotify {
		args, err := parseArgs(call.Args)
		if err != nil {
			return ""
		}
		room, ok := sealedRoom(call.NoticeDestinations, args.Destination)
		if !ok {
			return ""
		}
		return room.Channel + "/" + room.Conversation
	}
	if binder, ok := l.base.(engine.ApprovalBinder); ok {
		return binder.ApprovalBinding(call)
	}
	return ""
}

func (l *Layer) Reserve(ctx context.Context, call engine.Call) error {
	if call.Tool == domain.ToolNotify {
		return nil
	}
	if l.base == nil {
		return fmt.Errorf("notify: no tool layer for %s", call.Tool)
	}
	return l.base.Reserve(ctx, call)
}

func (l *Layer) Invoke(ctx context.Context, call engine.Call) (engine.ToolResult, error) {
	if call.Tool == domain.ToolNotify {
		result, err := l.notify(ctx, call)
		l.count(result, err)
		return result, err
	}
	if l.base == nil {
		return engine.ToolResult{}, fmt.Errorf("notify: no tool layer for %s", call.Tool)
	}
	return l.base.Invoke(ctx, call)
}

func (l *Layer) count(result engine.ToolResult, err error) {
	switch {
	case l.metrics == nil || err != nil:
	case result.Failed:
		l.metrics.ChannelFailure(channel.MetricTaskNoticesQueued, result.ErrorCode)
	default:
		l.metrics.ChannelSweep(channel.MetricTaskNoticesQueued, channel.MetricResultOK, 1)
	}
}
