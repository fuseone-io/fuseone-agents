package notify

import (
	"context"
	"fmt"
	"slices"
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

func (m *Memory) Posted(_ context.Context, run domain.RunID, key, _ string, _ time.Time) error {
	return m.settle(run, key, func(e *memoryEntry) { e.done = true })
}

func (m *Memory) Failed(_ context.Context, run domain.RunID, key, _ string, at time.Time) error {
	return m.settle(run, key, func(e *memoryEntry) {
		e.Failures++
		e.lastSeen, e.claimedUntil = at, time.Time{}
	})
}

func (m *Memory) Stopped(_ context.Context, run domain.RunID, key, _ string, _ time.Time) error {
	return m.settle(run, key, func(e *memoryEntry) { e.done = true })
}

func (m *Memory) Expire(_ context.Context, now time.Time) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := 0
	for _, e := range m.entries {
		if !e.done && !e.QueuedAt.After(now.Add(-Window)) && !e.claimedUntil.After(now) {
			e.done = true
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
