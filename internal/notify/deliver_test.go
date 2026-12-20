package notify_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/fuseone/agents/internal/channel"
	"github.com/fuseone/agents/internal/domain"
	"github.com/fuseone/agents/internal/engine"
	"github.com/fuseone/agents/internal/notify"
)

/*
The sweep posts what the queue holds (NT-022), judging each notice again at
the moment it leaves: the room must still be opted in, its mention list is the
one configured now, and the words must be the ones the call stored. A revoked
room or unverifiable words end the notice; a failed post is tried again on the
announcement schedule; a post whose acknowledgement is lost may go out twice,
which is the one duplicate the design accepts.
*/

type liveRooms struct {
	mu       sync.Mutex
	open     bool
	mentions []channel.AllowedMention
}

func (r *liveRooms) NoticeRoom(_ context.Context, _ domain.Scope, _ domain.AgentID, b domain.NoticeDestination) (channel.Conversation, bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return channel.Conversation{Channel: b.Channel, ID: b.Conversation, AllowedMentions: r.mentions}, r.open, nil
}

func (r *liveRooms) revoke() { r.mu.Lock(); r.open = false; r.mu.Unlock() }

type sent struct {
	room channel.Conversation
	msg  channel.Message
}

type poster struct {
	mu   sync.Mutex
	sent []sent
	fail error
}

func (p *poster) Post(_ context.Context, c channel.Conversation, m channel.Message) (string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.fail != nil {
		return "", p.fail
	}
	p.sent = append(p.sent, sent{c, m})
	return "1700000000.000100", nil
}

func (p *poster) count() int { p.mu.Lock(); defer p.mu.Unlock(); return len(p.sent) }

type clock struct{ at time.Time }

func (c *clock) Now() time.Time { return c.at }

// lossy loses the acknowledgement of the first post it is told about.
type lossy struct {
	notify.Queue
	once sync.Once
}

func (l *lossy) Posted(ctx context.Context, run domain.RunID, key, ref string, at time.Time) error {
	lost := false
	l.once.Do(func() { lost = true })
	if lost {
		return errors.New("connection reset after Slack answered")
	}
	return l.Queue.Posted(ctx, run, key, ref, at)
}

type sweepFixture struct {
	sweeper *notify.Sweeper
	queue   notify.Queue
	content *engine.MemoryContent
	rooms   *liveRooms
	poster  *poster
	clock   *clock
}

func newSweep(t *testing.T, words string, queue notify.Queue) sweepFixture {
	t.Helper()
	f := sweepFixture{
		queue: queue, content: engine.NewMemoryContent(),
		rooms: &liveRooms{open: true}, poster: &poster{}, clock: &clock{at: t0},
	}
	ref, err := f.content.Put(t.Context(), "run-1", 7, []byte(words))
	if err != nil {
		t.Fatal(err)
	}
	e := entry("run-1", "run-1/7")
	e.TextRef, e.TextDigest = ref, notify.Digest([]byte(words))
	mustQueue(t, queue, e)
	f.sweeper = notify.NewSweeper(queue, f.rooms, f.content, f.poster, f.clock, "https://fuse.example")
	return f
}

func TestSweep_postsTheWordsAtTheTopOfTheBoundRoomOnce(t *testing.T) {
	t.Parallel()
	f := newSweep(t, "Two IPs blocked.", notify.NewMemory())
	f.rooms.mentions = []channel.AllowedMention{{ID: "U123ABC"}}

	if n, err := f.sweeper.Sweep(t.Context(), 10); n != 1 || err != nil {
		t.Fatalf("Sweep = %d, %v; want one posted", n, err)
	}
	got := f.poster.sent[0]
	if got.room.Channel != "slack-main" || got.room.ID != "C0OPS" || got.room.Thread != "" {
		t.Errorf("posted to %+v, want the bound room at the top level", got.room)
	}
	if len(got.room.AllowedMentions) != 0 {
		t.Errorf("mentions = %v, want none: the notice was queued calling nobody", got.room.AllowedMentions)
	}
	m := got.msg
	if m.Event != channel.EventNotice || m.NoticeText != "Two IPs blocked." || m.Agent != "fraud-sentinel" ||
		m.RunID != "run-1" || m.Link != "https://fuse.example/runs/run-1" {
		t.Errorf("message = %+v", m)
	}
	f.clock.at = t0.Add(3 * time.Hour)
	if n, _ := f.sweeper.Sweep(t.Context(), 10); n != 0 || f.poster.count() != 1 {
		t.Fatal("a confirmed notice was posted again")
	}
}

func TestSweep_aRoomRevokedWhileQueued_endsTheNoticeUnsent(t *testing.T) {
	t.Parallel()
	f := newSweep(t, "words", notify.NewMemory())
	f.rooms.revoke()

	_, err := f.sweeper.Sweep(t.Context(), 10)
	if codes := channel.FailureCodes(err); len(codes) != 1 || codes[0] != notify.CodeRoomRevoked {
		t.Fatalf("codes = %v, want %s", codes, notify.CodeRoomRevoked)
	}
	f.rooms.mu.Lock()
	f.rooms.open = true
	f.rooms.mu.Unlock()
	f.clock.at = t0.Add(3 * time.Hour)
	if _, err := f.sweeper.Sweep(t.Context(), 10); err != nil || f.poster.count() != 0 {
		t.Fatalf("posted %d after revocation (err %v); a stopped notice must stay stopped", f.poster.count(), err)
	}
}

func TestSweep_wordsErasedOrAltered_areNeverPosted(t *testing.T) {
	t.Parallel()
	for name, spoil := range map[string]func(t *testing.T, f *sweepFixture){
		"erased": func(t *testing.T, f *sweepFixture) {
			if _, err := f.content.Erase(t.Context(), "run", "run-1", "subject request"); err != nil {
				t.Fatal(err)
			}
		},
		"altered": func(_ *testing.T, f *sweepFixture) {
			f.sweeper = notify.NewSweeper(&tampered{Queue: f.queue}, f.rooms, f.content, f.poster, f.clock, "https://fuse.example")
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newSweep(t, "words", notify.NewMemory())
			spoil(t, &f)
			_, err := f.sweeper.Sweep(t.Context(), 10)
			if codes := channel.FailureCodes(err); len(codes) != 1 || codes[0] != notify.CodeContentUnverified {
				t.Fatalf("codes = %v, want %s", codes, notify.CodeContentUnverified)
			}
			if f.poster.count() != 0 {
				t.Fatal("unverifiable words were posted")
			}
		})
	}
}

// tampered hands the sweep an entry whose digest no longer matches its words.
type tampered struct{ notify.Queue }

func (q *tampered) Claim(ctx context.Context, now time.Time, lease time.Duration) (notify.Pending, bool, error) {
	p, ok, err := q.Queue.Claim(ctx, now, lease)
	p.TextDigest = notify.Digest([]byte("what the call stored"))
	return p, ok, err
}

func TestSweep_aFailedPost_isTriedAgainOnTheSchedule(t *testing.T) {
	t.Parallel()
	f := newSweep(t, "words", notify.NewMemory())
	f.poster.fail = channel.NewError(channel.CodeConversationUnavailable, "not_in_channel")

	_, err := f.sweeper.Sweep(t.Context(), 10)
	if codes := channel.FailureCodes(err); len(codes) != 1 || codes[0] != channel.CodeConversationUnavailable {
		t.Fatalf("codes = %v, want the post's own code", codes)
	}
	f.poster.fail = nil
	f.clock.at = t0.Add(59 * time.Second)
	if n, _ := f.sweeper.Sweep(t.Context(), 10); n != 0 {
		t.Fatal("retried before the schedule's first minute")
	}
	f.clock.at = t0.Add(time.Minute)
	if n, err := f.sweeper.Sweep(t.Context(), 10); n != 1 || err != nil {
		t.Fatalf("Sweep = %d, %v; want the retry posted", n, err)
	}
}

func TestSweep_aLostAcknowledgement_mayPostTwiceButNeverLosesTheNotice(t *testing.T) {
	t.Parallel()
	f := newSweep(t, "words", notify.NewMemory())
	f.sweeper = notify.NewSweeper(&lossy{Queue: f.queue}, f.rooms, f.content, f.poster, f.clock, "https://fuse.example")

	if _, err := f.sweeper.Sweep(t.Context(), 10); err == nil {
		t.Fatal("a lost acknowledgement was not reported")
	}
	f.clock.at = t0.Add(notify.Lease)
	if n, err := f.sweeper.Sweep(t.Context(), 10); n != 1 || err != nil {
		t.Fatalf("Sweep = %d, %v; want the notice posted again once its claim lapsed", n, err)
	}
	if f.poster.count() != 2 {
		t.Fatalf("posted %d times, want the accepted duplicate", f.poster.count())
	}
}

func TestSweep_aClosedWindow_isReportedAsExpired(t *testing.T) {
	t.Parallel()
	f := newSweep(t, "words", notify.NewMemory())
	f.poster.fail = channel.NewError(channel.CodeConversationUnavailable, "not_in_channel")
	_, _ = f.sweeper.Sweep(t.Context(), 10)

	f.clock.at = t0.Add(notify.Window)
	_, err := f.sweeper.Sweep(t.Context(), 10)
	if codes := channel.FailureCodes(err); len(codes) != 1 || codes[0] != notify.CodeExpired {
		t.Fatalf("codes = %v, want %s", codes, notify.CodeExpired)
	}
}

// A room revoked while a notice waits for its retry stops the retry: the
// notice is judged again, never posted on the strength of the first attempt.
func TestSweep_aRoomRevokedDuringTheRetry_endsTheNoticeUnsent(t *testing.T) {
	t.Parallel()
	f := newSweep(t, "words", notify.NewMemory())
	f.poster.fail = channel.NewError(channel.CodeConversationUnavailable, "not_in_channel")
	_, _ = f.sweeper.Sweep(t.Context(), 10)

	f.poster.fail = nil
	f.rooms.revoke()
	f.clock.at = t0.Add(time.Minute)
	_, err := f.sweeper.Sweep(t.Context(), 10)
	if codes := channel.FailureCodes(err); len(codes) != 1 || codes[0] != notify.CodeRoomRevoked || f.poster.count() != 0 {
		t.Fatalf("codes = %v, posted %d; want the retry stopped unsent", codes, f.poster.count())
	}
}

/*
A marker calls a person only if the room allowed them both when the notice was
queued and when it is sent. A person added in between was not someone the
administrator let this notice call, and a person removed in between is someone
the administrator no longer lets anything call.
*/
func TestSweep_aMarkerCallsOnlyWhoTheRoomAllowedAtQueueingAndAtSend(t *testing.T) {
	t.Parallel()
	u := channel.AllowedMention{ID: "U123ABC"}
	cases := []struct {
		name         string
		queued, sent []channel.AllowedMention
		want         int
	}{
		{"allowed at both", []channel.AllowedMention{u}, []channel.AllowedMention{u}, 1},
		{"added after queueing", nil, []channel.AllowedMention{u}, 0},
		{"removed before sending", []channel.AllowedMention{u}, nil, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			rooms, queue, content := &liveRooms{open: true, mentions: tc.queued}, notify.NewMemory(), engine.NewMemoryContent()
			layer := notify.NewLayer(nil, nil, content, queue, rooms)
			res, err := layer.Invoke(t.Context(), notifyCall(argsOf("#sec-ops", "{{mention:U123ABC}} please review")))
			if err != nil || res.Failed {
				t.Fatalf("Invoke = %+v, %v", res, err)
			}
			rooms.mu.Lock()
			rooms.mentions = tc.sent
			rooms.mu.Unlock()
			posts := &poster{}
			sweeper := notify.NewSweeper(queue, rooms, content, posts, &clock{at: t0}, "https://fuse.example")
			if n, err := sweeper.Sweep(t.Context(), 1); n != 1 || err != nil {
				t.Fatalf("Sweep = %d, %v", n, err)
			}
			if got := posts.sent[0].room.AllowedMentions; len(got) != tc.want {
				t.Fatalf("the renderer may call %v, want %d people", got, tc.want)
			}
		})
	}
}
