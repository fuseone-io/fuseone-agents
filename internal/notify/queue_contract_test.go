package notify_test

import (
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/fuseone/agents/internal/domain"
	"github.com/fuseone/agents/internal/notify"
	"github.com/fuseone/agents/internal/testdb"
)

/*
The queue's contract (NT-022), held by the fake and by Postgres alike.

One accepted call is one durable entry, and the entry is what spends quota: at
most 5 per run and 200 per room per UTC day, reserved together, so no
interleaving of calls queues a sixth or a 201st. A repeat of a call queues
nothing and spends nothing. Delivery claims one entry at a time, never the
same one twice while a claim holds, retries a failure on the announcement
schedule, and gives up only when the day-long window closes.
*/

var t0 = time.Date(2026, 12, 19, 9, 0, 0, 0, time.UTC)

var ops = domain.NoticeDestination{Name: "#sec-ops", Channel: "slack-main", Conversation: "C0OPS"}

func entry(run domain.RunID, key string) notify.Entry {
	return notify.Entry{
		Run: run, Key: key, Agent: "fraud-sentinel", Scope: domain.Scope{Company: "acme", Area: "sec"},
		Room: ops, TextRef: "content/" + string(run) + "/" + key, TextDigest: "sha256:abc", QueuedAt: t0,
	}
}

type queues map[string]func(t *testing.T) notify.Queue

func eachQueue() queues {
	return queues{
		"memory": func(*testing.T) notify.Queue { return notify.NewMemory() },
		"postgres": func(t *testing.T) notify.Queue {
			return notify.NewPostgres(testdb.Isolated(t))
		},
	}
}

func (qs queues) run(t *testing.T, test func(t *testing.T, q notify.Queue)) {
	t.Helper()
	for name, open := range qs {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			test(t, open(t))
		})
	}
}

func TestEnqueue_theSameCallTwice_queuesOneEntryAndSpendsOnce(t *testing.T) {
	t.Parallel()
	eachQueue().run(t, func(t *testing.T, q notify.Queue) {
		for i := range 2 {
			queued, err := q.Enqueue(t.Context(), entry("run-1", "call-1"))
			if err != nil || queued != (i == 0) {
				t.Fatalf("attempt %d: queued=%v err=%v, want only the first to queue", i, queued, err)
			}
		}
		for i := 2; i <= notify.RunCap; i++ {
			if _, err := q.Enqueue(t.Context(), entry("run-1", fmt.Sprintf("call-%d", i))); err != nil {
				t.Fatalf("call %d of %d refused: %v; the repeat spent quota", i, notify.RunCap, err)
			}
		}
	})
}

func TestEnqueue_concurrentCallsOfOneRun_queueExactlyTheRunCap(t *testing.T) {
	t.Parallel()
	eachQueue().run(t, func(t *testing.T, q notify.Queue) {
		queued, capped := race(t, 12, func(i int) notify.Entry {
			return entry("run-1", fmt.Sprintf("call-%d", i))
		}, q)
		if queued != notify.RunCap || capped != 12-notify.RunCap {
			t.Fatalf("queued=%d capped=%d, want %d and %d", queued, capped, notify.RunCap, 12-notify.RunCap)
		}
	})
}

func TestEnqueue_concurrentRunsOnOneRoom_queueExactlyTheDailyCap(t *testing.T) {
	t.Parallel()
	eachQueue().run(t, func(t *testing.T, q notify.Queue) {
		total := notify.RoomDailyCap + 8
		queued, capped := race(t, total, func(i int) notify.Entry {
			return entry(domain.RunID(fmt.Sprintf("run-%d", i)), "call")
		}, q)
		if queued != notify.RoomDailyCap || capped != 8 {
			t.Fatalf("queued=%d capped=%d, want %d and 8", queued, capped, notify.RoomDailyCap)
		}
		tomorrow := entry("run-next-day", "call")
		tomorrow.QueuedAt = t0.Add(24 * time.Hour)
		if _, err := q.Enqueue(t.Context(), tomorrow); err != nil {
			t.Fatalf("the next UTC day was refused: %v", err)
		}
	})
}

func race(t *testing.T, n int, make func(int) notify.Entry, q notify.Queue) (queued, capped int) {
	t.Helper()
	var mu sync.Mutex
	var wg sync.WaitGroup
	for i := range n {
		wg.Go(func() {
			ok, err := q.Enqueue(t.Context(), make(i))
			mu.Lock()
			defer mu.Unlock()
			switch {
			case errors.Is(err, notify.ErrCapReached):
				capped++
			case err != nil:
				t.Errorf("enqueue %d: %v", i, err)
			case ok:
				queued++
			}
		})
	}
	wg.Wait()
	return queued, capped
}

func TestClaim_oneEntryIsHeldByOneClaimUntilItsLeaseEnds(t *testing.T) {
	t.Parallel()
	eachQueue().run(t, func(t *testing.T, q notify.Queue) {
		mustQueue(t, q, entry("run-1", "call-1"))
		first, ok, err := q.Claim(t.Context(), t0, time.Minute)
		if err != nil || !ok || first.Key != "call-1" || first.Room != ops {
			t.Fatalf("claim = %+v ok=%v err=%v, want the queued entry", first, ok, err)
		}
		if _, again, _ := q.Claim(t.Context(), t0.Add(30*time.Second), time.Minute); again {
			t.Fatal("an entry under a live claim was claimed again")
		}
		// A worker that posted and lost the acknowledgement never records it:
		// once the lease ends the entry is due again, and may post twice.
		if _, again, _ := q.Claim(t.Context(), t0.Add(2*time.Minute), time.Minute); !again {
			t.Fatal("an entry whose claim lapsed was never retried")
		}
	})
}

func TestPosted_aConfirmedEntryIsNeverClaimedAgain(t *testing.T) {
	t.Parallel()
	eachQueue().run(t, func(t *testing.T, q notify.Queue) {
		mustQueue(t, q, entry("run-1", "call-1"))
		got := mustClaim(t, q, t0)
		if err := q.Posted(t.Context(), got.Run, got.Key, "1700000000.0001", t0); err != nil {
			t.Fatalf("Posted: %v", err)
		}
		if _, again, _ := q.Claim(t.Context(), t0.Add(3*time.Hour), time.Minute); again {
			t.Fatal("a posted notice was claimed again")
		}
	})
}

func TestFailed_retriesOnTheAnnouncementScheduleInsideTheWindow(t *testing.T) {
	t.Parallel()
	eachQueue().run(t, func(t *testing.T, q notify.Queue) {
		mustQueue(t, q, entry("run-1", "call-1"))
		at := t0
		for failures, wait := range []time.Duration{time.Minute, 2 * time.Minute, 4 * time.Minute} {
			got := mustClaim(t, q, at)
			if err := q.Failed(t.Context(), got.Run, got.Key, "slack_not_in_channel", at); err != nil {
				t.Fatalf("Failed: %v", err)
			}
			if _, early, _ := q.Claim(t.Context(), at.Add(wait-time.Second), time.Minute); early {
				t.Fatalf("after %d failures, retried before %s", failures+1, wait)
			}
			at = at.Add(wait)
		}
		mustClaim(t, q, at)
	})
}

func TestStopped_andTheClosedWindow_endDelivery(t *testing.T) {
	t.Parallel()
	eachQueue().run(t, func(t *testing.T, q notify.Queue) {
		mustQueue(t, q, entry("run-1", "revoked"))
		got := mustClaim(t, q, t0)
		if err := q.Stopped(t.Context(), got.Run, got.Key, "notice_room_revoked", t0); err != nil {
			t.Fatalf("Stopped: %v", err)
		}
		mustQueue(t, q, entry("run-1", "late"))
		fresh := entry("run-2", "fresh")
		fresh.QueuedAt = t0.Add(23 * time.Hour)
		mustQueue(t, q, fresh)
		if got, ok, _ := q.Claim(t.Context(), t0.Add(24*time.Hour), time.Minute); !ok || got.Key != "fresh" {
			t.Fatalf("claimed %+v (ok=%v), want only the entry still inside its window", got, ok)
		}
		if err := q.Failed(t.Context(), "run-2", "fresh", "slack_unavailable", t0.Add(24*time.Hour)); err != nil {
			t.Fatalf("Failed: %v", err)
		}
		expired, err := q.Expire(t.Context(), t0.Add(24*time.Hour))
		if err != nil || expired != 1 {
			t.Fatalf("Expire = %d, %v; want the one entry whose window closed", expired, err)
		}
	})
}

func mustQueue(t *testing.T, q notify.Queue, e notify.Entry) {
	t.Helper()
	if queued, err := q.Enqueue(t.Context(), e); err != nil || !queued {
		t.Fatalf("Enqueue: queued=%v err=%v", queued, err)
	}
}

func mustClaim(t *testing.T, q notify.Queue, at time.Time) notify.Pending {
	t.Helper()
	got, ok, err := q.Claim(t.Context(), at, time.Minute)
	if err != nil || !ok {
		t.Fatalf("Claim at %s: ok=%v err=%v", at.Format(time.TimeOnly), ok, err)
	}
	return got
}

func TestClaim_concurrentSweeps_neverHoldTheSameEntry(t *testing.T) {
	t.Parallel()
	eachQueue().run(t, func(t *testing.T, q notify.Queue) {
		for i := range 3 {
			mustQueue(t, q, entry(domain.RunID(fmt.Sprintf("run-%d", i)), "call"))
		}
		var mu sync.Mutex
		var wg sync.WaitGroup
		held := map[domain.RunID]int{}
		for range 12 {
			wg.Go(func() {
				got, ok, err := q.Claim(t.Context(), t0, time.Minute)
				if err != nil {
					t.Errorf("Claim: %v", err)
				}
				if ok {
					mu.Lock()
					held[got.Run]++
					mu.Unlock()
				}
			})
		}
		wg.Wait()
		if len(held) != 3 {
			t.Errorf("claimed %v, want each of the three entries", held)
		}
		for run, n := range held {
			if n != 1 {
				t.Errorf("%s held by %d sweeps at once", run, n)
			}
		}
	})
}

// The people a notice may call are fixed when it is queued, and the sweep that
// claims it reads back exactly those.
func TestClaim_returnsTheMentionsFixedAtQueueing(t *testing.T) {
	t.Parallel()
	eachQueue().run(t, func(t *testing.T, q notify.Queue) {
		e := entry("run-1", "call-1")
		e.Mentions = []string{"U123ABC", "S0GROUP1"}
		if _, err := q.Enqueue(t.Context(), e); err != nil {
			t.Fatalf("Enqueue: %v", err)
		}
		e.Mentions[0] = "U999ZZZ"
		got, ok, err := q.Claim(t.Context(), t0, time.Minute)
		if err != nil || !ok {
			t.Fatalf("Claim = %v, %v", ok, err)
		}
		if want := []string{"U123ABC", "S0GROUP1"}; !slices.Equal(got.Mentions, want) {
			t.Fatalf("mentions = %v, want %v", got.Mentions, want)
		}
	})
}

// What became of each notice a run queued is readable by the run, oldest
// first: still queued, failing and to be tried again, posted, or given up on
// with the reason (NT-022). Another run's notices are not in its answer.
func TestForRun_answersEachNoticesDeliveryState(t *testing.T) {
	t.Parallel()
	eachQueue().run(t, func(t *testing.T, q notify.Queue) {
		for i, key := range []string{"call-1", "call-2", "call-3", "call-4", "call-5"} {
			e := entry("run-1", key)
			e.QueuedAt = t0.Add(time.Duration(i) * time.Second)
			if _, err := q.Enqueue(t.Context(), e); err != nil {
				t.Fatalf("Enqueue %s: %v", key, err)
			}
		}
		if _, err := q.Enqueue(t.Context(), entry("run-2", "call-1")); err != nil {
			t.Fatalf("Enqueue run-2: %v", err)
		}
		ctx, at := t.Context(), t0.Add(time.Minute)
		settle(t, q.Posted(ctx, "run-1", "call-2", "slack-ts", at))
		settle(t, q.Failed(ctx, "run-1", "call-3", "delivery_failed", at))
		settle(t, q.Stopped(ctx, "run-1", "call-4", notify.CodeRoomRevoked, at))
		if _, err := q.Expire(ctx, t0.Add(notify.Window+5*time.Second)); err != nil {
			t.Fatalf("Expire: %v", err)
		}

		got, err := q.(notify.Deliveries).ForRun(ctx, "run-1")
		if err != nil {
			t.Fatalf("ForRun: %v", err)
		}
		want := []notify.Delivery{
			{Key: "call-1", Destination: ops.Name, State: notify.DeliveryStopped, Code: notify.CodeExpired},
			{Key: "call-2", Destination: ops.Name, State: notify.DeliveryPosted},
			{Key: "call-3", Destination: ops.Name, State: notify.DeliveryStopped, Code: notify.CodeExpired, Failures: 1},
			{Key: "call-4", Destination: ops.Name, State: notify.DeliveryStopped, Code: notify.CodeRoomRevoked},
			{Key: "call-5", Destination: ops.Name, State: notify.DeliveryStopped, Code: notify.CodeExpired},
		}
		if !slices.EqualFunc(got, want, sameDelivery) {
			t.Fatalf("deliveries = %+v\nwant %+v", got, want)
		}
	})
}

// A notice still owed reads as queued until it fails, and as retrying after.
func TestForRun_aNoticeStillOwed_isQueuedThenRetrying(t *testing.T) {
	t.Parallel()
	eachQueue().run(t, func(t *testing.T, q notify.Queue) {
		ctx := t.Context()
		if _, err := q.Enqueue(ctx, entry("run-1", "call-1")); err != nil {
			t.Fatalf("Enqueue: %v", err)
		}
		state := func() notify.Delivery {
			got, err := q.(notify.Deliveries).ForRun(ctx, "run-1")
			if err != nil || len(got) != 1 {
				t.Fatalf("ForRun = %+v, %v", got, err)
			}
			return got[0]
		}
		if got := state(); got.State != notify.DeliveryQueued || got.Code != "" {
			t.Fatalf("before any attempt: %+v, want queued", got)
		}
		settle(t, q.Failed(ctx, "run-1", "call-1", "delivery_failed", t0.Add(time.Minute)))
		if got := state(); got.State != notify.DeliveryRetrying || got.Code != "delivery_failed" || got.Failures != 1 {
			t.Fatalf("after a failure: %+v, want retrying with its reason", got)
		}
	})
}

func settle(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatalf("settle: %v", err)
	}
}

func sameDelivery(a, b notify.Delivery) bool {
	return a.Key == b.Key && a.Destination == b.Destination && a.State == b.State &&
		a.Code == b.Code && a.Failures == b.Failures
}

// A notice posted after failing reads as posted with no failure standing,
// though how often it failed before is kept.
func TestForRun_aNoticePostedAfterAFailure_hasNoStandingCode(t *testing.T) {
	t.Parallel()
	eachQueue().run(t, func(t *testing.T, q notify.Queue) {
		ctx := t.Context()
		if _, err := q.Enqueue(ctx, entry("run-1", "call-1")); err != nil {
			t.Fatalf("Enqueue: %v", err)
		}
		settle(t, q.Failed(ctx, "run-1", "call-1", "delivery_failed", t0.Add(time.Minute)))
		settle(t, q.Posted(ctx, "run-1", "call-1", "ts", t0.Add(3*time.Minute)))
		got, err := q.(notify.Deliveries).ForRun(ctx, "run-1")
		if err != nil || len(got) != 1 {
			t.Fatalf("ForRun = %+v, %v", got, err)
		}
		if got[0].State != notify.DeliveryPosted || got[0].Code != "" || got[0].Failures != 1 {
			t.Fatalf("delivery = %+v, want posted, no code, one past failure", got[0])
		}
	})
}
