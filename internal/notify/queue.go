// Package notify is $fuseone.notify (NT-022): the tool that queues an agent's
// notice for a room an administrator opted in, the queue that holds it, and
// the sweep that posts it.
package notify

import (
	"context"
	"errors"
	"time"

	"github.com/fuseone/agents/internal/domain"
)

const (
	// RunCap is how many notices one run may queue.
	RunCap = 5
	// RoomDailyCap is how many notices one room accepts per UTC day, from
	// every agent together.
	RoomDailyCap = 200
	// Window is how long a queued notice is tried before it is given up.
	Window = 24 * time.Hour
)

// ErrCapReached is a call past either cap. Nothing was queued for it.
var ErrCapReached = errors.New("notify: notice cap reached")

/*
Entry is one accepted call: the run, the call's own idempotency key, the room
it is bound to and a reference to the words in the run's content. The words
themselves are never here, so the queue, its logs and its metrics hold no text
a model wrote.
*/
type Entry struct {
	Run   domain.RunID
	Key   string
	Agent domain.AgentID
	Scope domain.Scope
	Room  domain.NoticeDestination

	TextRef    string
	TextDigest string
	QueuedAt   time.Time

	// Mentions are the people the words call that the room allowed when the
	// call was accepted. A send calls only those the room still allows then.
	Mentions []string
}

// Pending is an entry a sweep has claimed, and how often it failed before.
type Pending struct {
	Entry
	Failures int
}

/*
Queue holds accepted notices until they are posted or given up.

Enqueue answers false for a call already queued: the repeat spends no quota.
Claim takes one due entry and holds it for lease; a sweep that dies holding it
releases it when the lease ends, and a post whose acknowledgement was lost is
posted again then. Posted, Failed and Stopped settle a claim. Expire gives up
on entries whose window closed and answers how many.
*/
type Queue interface {
	Enqueue(ctx context.Context, e Entry) (bool, error)
	Claim(ctx context.Context, now time.Time, lease time.Duration) (Pending, bool, error)
	Posted(ctx context.Context, run domain.RunID, key, ref string, at time.Time) error
	Failed(ctx context.Context, run domain.RunID, key, code string, at time.Time) error
	Stopped(ctx context.Context, run domain.RunID, key, code string, at time.Time) error
	Expire(ctx context.Context, now time.Time) (int, error)
}

// day is the UTC day a notice counts against.
func day(at time.Time) time.Time {
	y, m, d := at.UTC().Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

// retryAfter is the announcement schedule: a minute after the first failure,
// doubling, never more than two hours. postgres.go writes the same in SQL.
func retryAfter(failures int) time.Duration {
	wait := time.Minute << min(max(failures-1, 0), 7)
	return min(wait, 2*time.Hour)
}
