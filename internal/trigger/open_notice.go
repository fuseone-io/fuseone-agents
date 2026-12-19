package trigger

import (
	"context"
	"fmt"

	"github.com/fuseone/agents/internal/domain"
)

// NoticeRooms lists the rooms an agent in a scope may notify (NT-022).
type NoticeRooms interface {
	NoticeDestinations(ctx context.Context, scope domain.Scope, agent domain.AgentID) ([]domain.NoticeDestination, error)
}

// WithNoticeRooms wires the rooms a run may notify. Without it no run carries
// a list, and no run is offered $fuseone.notify.
func (o *Opener) WithNoticeRooms(rooms NoticeRooms) *Opener {
	o.notices = rooms
	return o
}

/*
noticeDestinationsFor is the list sealed on the opening step.

A simulation reaches no room, so it gets none, and a governed ticket run is
never offered the tool. Neither asks: a lookup whose answer is thrown away is
a failure that can refuse a run for nothing. A list that cannot be read
refuses the run rather than opening it without one, because the same run
opened a minute later would be offered a tool this one silently was not.
*/
func (o *Opener) noticeDestinationsFor(ctx context.Context, req Request, published domain.AgentSummary) ([]domain.NoticeDestination, error) {
	if o.notices == nil || req.Simulation != "" || req.Ticket != nil {
		return nil, nil
	}
	rooms, err := o.notices.NoticeDestinations(ctx, published.Scope, published.ID)
	if err != nil {
		return nil, fmt.Errorf("trigger: read notice rooms: %w", err)
	}
	return rooms, nil
}
