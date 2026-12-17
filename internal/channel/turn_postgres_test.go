package channel_test

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/fuseone/agents/internal/channel"
	"github.com/fuseone/agents/internal/testdb"
)

/*
Two workers sweeping at once tell a conversation once.

Every worker replica runs the announcement sweep on the same 30-second clock,
and a sweep asks "has this been said?" before it posts and records the answer
only after. Two replicas whose clocks line up both hear "no", both post, and
the second record is swallowed by the table's conflict clause: every card in
the channel twice, for as long as the clocks stay aligned. A rollout that
starts both workers within the same second aligns them until the next restart.

So the first replica is held inside its post — the window the defect lives in —
and the second sweeps the same database meanwhile.
*/
func TestSweep_twoReplicasAtOnce_announceOnce(t *testing.T) {
	store, pool := channelStore(t)
	awaitApproval(t, pool, "run-waiting")

	posts := newHeldPoster()
	replicas := []*channel.Postgres{store, channel.NewPostgres(testdb.Pool(t))}
	replica := func(n int) *channel.Reporter {
		return replicaOf(replicas[n], posts)
	}

	first := make(chan error, 1)
	go func() {
		_, err := replica(0).Sweep(t.Context(), 50)
		first <- err
	}()
	select {
	case <-posts.inside:
	case <-time.After(30 * time.Second):
		t.Fatal("the first replica never reached its post")
	}

	if _, err := replica(1).Sweep(t.Context(), 50); err != nil {
		t.Fatalf("second replica: %v", err)
	}
	close(posts.release)
	if err := <-first; err != nil {
		t.Fatalf("first replica: %v", err)
	}

	if got := posts.count(); got != 1 {
		t.Fatalf("posted %d times, want the conversation told once", got)
	}
}

// A sweep that finishes gives the turn back: the next one, on another replica,
// is not shut out by a pass that is over. Another replica, because a session
// lock is reentrant: the same connection would take it again even if the first
// pass had never let go.
func TestSweep_afterAnotherReplicasPass_takesItsTurn(t *testing.T) {
	store, pool := channelStore(t)
	posts := newHeldPoster()
	close(posts.release)
	replicas := []*channel.Postgres{store, channel.NewPostgres(testdb.Pool(t))}
	replica := func(n int) *channel.Reporter {
		return replicaOf(replicas[n], posts)
	}

	if _, err := replica(0).Sweep(t.Context(), 50); err != nil {
		t.Fatalf("first pass: %v", err)
	}
	awaitApproval(t, pool, "run-after")
	if _, err := replica(1).Sweep(t.Context(), 50); err != nil {
		t.Fatalf("second pass: %v", err)
	}

	if got := posts.count(); got != 1 {
		t.Fatalf("posted %d times, want the later run announced by the next pass", got)
	}
}

// replicaOf is one worker: its own pool, as each replica has, so the turn is
// decided between two sessions rather than inside one.
func replicaOf(store *channel.Postgres, posts channel.Poster) *channel.Reporter {
	return channel.NewReporter(store, fixedConversations{}, posts,
		func() time.Time { return noon }, nil).
		WithDeliveries(store).WithTurns(store)
}

// heldPoster holds its first post until released, and lets every other through.
type heldPoster struct {
	inside  chan struct{}
	release chan struct{}

	mu    sync.Mutex
	posts int
}

func newHeldPoster() *heldPoster {
	return &heldPoster{inside: make(chan struct{}), release: make(chan struct{})}
}

func (h *heldPoster) Post(ctx context.Context, _ channel.Conversation, _ channel.Message) (string, error) {
	h.mu.Lock()
	h.posts++
	first := h.posts == 1
	h.mu.Unlock()
	if first {
		close(h.inside)
		select {
		case <-h.release:
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}
	return "1786000000.000100", nil
}

func (h *heldPoster) count() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.posts
}
