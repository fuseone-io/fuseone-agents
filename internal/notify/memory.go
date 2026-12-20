package notify

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/fuseone/agents/internal/domain"
)

// Memory is the queue in a map, holding every invariant Postgres holds.
type Memory struct {
	mu      sync.Mutex
	entries []*memoryEntry
	runs    map[domain.RunID]int
	rooms   map[roomDay]int
}

type memoryEntry struct {
	Pending
	claimedUntil time.Time
	lastSeen     time.Time
	done         bool
	// What the run is shown: whether Slack took it, the last failure or why
	// it was given up on, and when it was settled.
	posted    bool
	code      string
	settledAt time.Time
}

type roomDay struct {
	channel, conversation string
	day                   time.Time
}

func NewMemory() *Memory {
	return &Memory{runs: map[domain.RunID]int{}, rooms: map[roomDay]int{}}
}

func (m *Memory) Enqueue(_ context.Context, e Entry) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.find(e.Run, e.Key) != nil {
		return false, nil
	}
	room := roomDay{e.Room.Channel, e.Room.Conversation, day(e.QueuedAt)}
	if m.runs[e.Run] >= RunCap || m.rooms[room] >= RoomDailyCap {
		return false, ErrCapReached
	}
	m.runs[e.Run]++
	m.rooms[room]++
	e.Mentions = slices.Clone(e.Mentions)
	m.entries = append(m.entries, &memoryEntry{Pending: Pending{Entry: e}})
	return true, nil
}

func (m *Memory) Claim(_ context.Context, now time.Time, lease time.Duration) (Pending, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	queued := slices.Clone(m.entries)
	slices.SortStableFunc(queued, func(a, b *memoryEntry) int { return a.QueuedAt.Compare(b.QueuedAt) })
	for _, e := range queued {
		if e.due(now) {
			e.claimedUntil = now.Add(lease)
			got := e.Pending
			got.Mentions = slices.Clone(got.Mentions)
			return got, true, nil
		}
	}
	return Pending{}, false, nil
}

func (e *memoryEntry) due(now time.Time) bool {
	switch {
	case e.done, !e.QueuedAt.After(now.Add(-Window)), e.claimedUntil.After(now):
		return false
	case e.Failures == 0:
		return true
	}
	return !e.lastSeen.Add(retryAfter(e.Failures)).After(now)
}

func (m *Memory) Posted(_ context.Context, run domain.RunID, key, _ string, at time.Time) error {
	// Posted, a past failure is history: no code stands, as Postgres reads it.
	return m.settle(run, key, func(e *memoryEntry) { e.done, e.posted, e.settledAt, e.code = true, true, at, "" })
}

func (m *Memory) Failed(_ context.Context, run domain.RunID, key, code string, at time.Time) error {
	return m.settle(run, key, func(e *memoryEntry) {
		e.Failures++
		e.lastSeen, e.claimedUntil, e.code = at, time.Time{}, code
	})
}

func (m *Memory) Stopped(_ context.Context, run domain.RunID, key, code string, at time.Time) error {
	return m.settle(run, key, func(e *memoryEntry) { e.stop(code, at) })
}

func (e *memoryEntry) stop(code string, at time.Time) {
	e.done, e.code, e.settledAt, e.claimedUntil = true, code, at, time.Time{}
}

func (m *Memory) Expire(_ context.Context, now time.Time) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := 0
	for _, e := range m.entries {
		if !e.done && !e.QueuedAt.After(now.Add(-Window)) && !e.claimedUntil.After(now) {
			e.stop(CodeExpired, now)
			n++
		}
	}
	return n, nil
}

func (m *Memory) settle(run domain.RunID, key string, apply func(*memoryEntry)) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	e := m.find(run, key)
	if e == nil {
		return fmt.Errorf("notify: no notice %s/%s", run, key)
	}
	apply(e)
	return nil
}

func (m *Memory) find(run domain.RunID, key string) *memoryEntry {
	for _, e := range m.entries {
		if e.Run == run && e.Key == key {
			return e
		}
	}
	return nil
}

func (m *Memory) ForRun(_ context.Context, run domain.RunID) ([]Delivery, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []Delivery
	for _, e := range m.entries {
		if e.Run != run {
			continue
		}
		out = append(out, Delivery{
			Key: e.Key, Destination: e.Room.Name, Code: e.code, Failures: e.Failures,
			State:    deliveryState(e.posted, e.done && !e.posted, e.Failures),
			QueuedAt: e.QueuedAt, SettledAt: e.settledAt,
		})
	}
	slices.SortStableFunc(out, func(a, b Delivery) int {
		if c := a.QueuedAt.Compare(b.QueuedAt); c != 0 {
			return c
		}
		return strings.Compare(a.Key, b.Key)
	})
	return out, nil
}
