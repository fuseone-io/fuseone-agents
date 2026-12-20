package httpapi

import (
	"context"
	"fmt"

	"github.com/fuseone/agents/internal/domain"
	"github.com/fuseone/agents/internal/httpapi/openapi"
	"github.com/fuseone/agents/internal/notify"
)

// WithNotices wires the queue the run's notices are read from (NT-022).
func (s *Server) WithNotices(notices notify.Deliveries) *Server {
	s.notices = notices
	return s
}

/*
ListRunNotices is what became of each notice a run queued.

Answered as the trail is: a run the caller cannot read, or one that does not
exist, is not found, so the answer never tells one from the other. Without a
queue wired the run has no notices to show.
*/
func (s *Server) ListRunNotices(
	ctx context.Context, req openapi.ListRunNoticesRequestObject,
) (openapi.ListRunNoticesResponseObject, error) {
	absent := openapi.ListRunNotices404ApplicationProblemPlusJSONResponse{
		NotFoundApplicationProblemPlusJSONResponse: notFound(req.RunId),
	}
	steps, err := s.store.Read(ctx, domain.RunID(req.RunId), domain.FirstSeq)
	if err != nil {
		if isNotFound(err) {
			return absent, nil
		}
		return nil, fmt.Errorf("read run for notices: %w", err)
	}
	if len(steps) == 0 || !mayRead(ctx, domain.PermRunRead, steps[0].Scope) {
		return absent, nil
	}
	out := openapi.ListRunNotices200JSONResponse{Items: []openapi.RunNotice{}}
	if s.notices == nil {
		return out, nil
	}
	deliveries, err := s.notices.ForRun(ctx, domain.RunID(req.RunId))
	if err != nil {
		return nil, fmt.Errorf("read notices of %s: %w", req.RunId, err)
	}
	for _, d := range deliveries {
		out.Items = append(out.Items, runNotice(d))
	}
	return out, nil
}

func runNotice(d notify.Delivery) openapi.RunNotice {
	n := openapi.RunNotice{
		Destination: d.Destination, State: openapi.RunNoticeState(d.State),
		Failures: d.Failures, QueuedAt: d.QueuedAt,
	}
	if d.Code != "" {
		n.Code = &d.Code
	}
	if !d.SettledAt.IsZero() {
		settled := d.SettledAt
		n.SettledAt = &settled
	}
	return n
}
