package notify

import (
	"context"
	"time"

	"github.com/fuseone/agents/internal/domain"
)

// What a run shows about each notice it queued (NT-022).
const (
	// DeliveryQueued is owed and not yet tried.
	DeliveryQueued = "queued"
	// DeliveryRetrying failed at least once and will be tried again.
	DeliveryRetrying = "retrying"
	// DeliveryPosted was taken by Slack.
	DeliveryPosted = "posted"
	// DeliveryStopped was given up on, for the reason in its code.
	DeliveryStopped = "stopped"
)

/*
Delivery is what became of one notice a run queued: the room by the name the
run was sealed with, where it stands, and the code of its last failure or of
why it was given up on. No word of the notice is here.

The ledger records the call and the queue's acceptance; what Slack then did is
a fact about a network, kept beside the ledger and shown with the run, so a
refusal and a failed delivery are both visible apart from the work's outcome.
*/
type Delivery struct {
	Key         string
	Destination string
	State       string
	Code        string
	Failures    int
	QueuedAt    time.Time
	// SettledAt is when it was posted or given up on; zero while owed.
	SettledAt time.Time
}

// Deliveries reads what became of a run's notices, oldest first.
type Deliveries interface {
	ForRun(ctx context.Context, run domain.RunID) ([]Delivery, error)
}

// deliveryState is where a notice stands, from what its row records.
func deliveryState(posted, stopped bool, failures int) string {
	switch {
	case posted:
		return DeliveryPosted
	case stopped:
		return DeliveryStopped
	case failures > 0:
		return DeliveryRetrying
	}
	return DeliveryQueued
}
