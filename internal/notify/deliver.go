package notify

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/fuseone/agents/internal/channel"
	"github.com/fuseone/agents/internal/channelmetrics"
	"github.com/fuseone/agents/internal/domain"
)

// Why a queued notice ended unsent.
const (
	CodeRoomRevoked       = channelmetrics.CodeNoticeRoomRevoked
	CodeContentUnverified = channelmetrics.CodeNoticeContentUnverified
	CodeExpired           = channelmetrics.CodeNoticeExpired
)

// Lease is how long a sweep holds a notice it claimed. Long enough for one
// post; a sweep that dies holding one releases it this much later.
const Lease = 2 * time.Minute

// Content reads the words a call stored.
type Content interface {
	Get(ctx context.Context, ref string) ([]byte, error)
}

// Clock is the sweep's time, injected so the schedule is testable.
type Clock interface{ Now() time.Time }

// Sweeper posts queued notices.
type Sweeper struct {
	queue   Queue
	rooms   Rooms
	content Content
	poster  channel.Poster
	clock   Clock
	baseURL string
}

func NewSweeper(queue Queue, rooms Rooms, content Content, poster channel.Poster, clock Clock, baseURL string) *Sweeper {
	return &Sweeper{queue: queue, rooms: rooms, content: content, poster: poster, clock: clock, baseURL: strings.TrimRight(baseURL, "/")}
}

/*
Sweep gives up on notices whose window closed, then posts up to limit due
ones, one claim at a time. It answers how many it posted, and every notice it
could not post as one joined error carrying that notice's code, so the sweep
loop counts each in the channel metrics without reading a word of it.
*/
func (s *Sweeper) Sweep(ctx context.Context, limit int) (int, error) {
	var errs []error
	expired, err := s.queue.Expire(ctx, s.clock.Now())
	if err != nil {
		return 0, err
	}
	// One error each, so each notice given up on counts once.
	for range expired {
		errs = append(errs, channel.NewError(CodeExpired, "notify: a notice expired unsent"))
	}
	posted := 0
	for range limit {
		// The clock is read at each claim, never once per sweep: a hold
		// measured from a time already past would end while this sweep is
		// still posting, and another worker would post the notice again.
		p, ok, err := s.queue.Claim(ctx, s.clock.Now(), Lease)
		if err != nil {
			errs = append(errs, err)
			break
		}
		if !ok {
			break
		}
		if err := s.deliver(ctx, p); err != nil {
			errs = append(errs, err)
			continue
		}
		posted++
	}
	return posted, errors.Join(errs...)
}

/*
deliver judges one notice again and posts it.

The room is asked for as it is configured now: still opted in, and with the
mention list it holds today. A marker calls only a person the room allowed
both when the call was accepted and now: one added since was never someone
this notice could call, and one removed since is someone nothing may call. Words that are gone or are not the ones the call
stored are never posted. Recording the post can fail after Slack took it; the
claim then lapses and the notice is posted again, which the contract accepts
rather than risk a notice nobody receives.
*/
func (s *Sweeper) deliver(ctx context.Context, p Pending) error {
	room, open, err := s.rooms.NoticeRoom(ctx, p.Scope, p.Agent, p.Room)
	if err != nil {
		return s.retry(ctx, p, channel.WrapError(channel.CodeConfigurationReadFailed, err))
	}
	if !open {
		return s.stop(ctx, p, CodeRoomRevoked)
	}
	words, err := s.content.Get(ctx, p.TextRef)
	if errors.Is(err, domain.ErrContentErased) || (err == nil && Digest(words) != p.TextDigest) {
		return s.stop(ctx, p, CodeContentUnverified)
	}
	if err != nil {
		return s.retry(ctx, p, channel.WrapError(channel.CodeDeliveryFailed, err))
	}
	room.AllowedMentions = slices.DeleteFunc(slices.Clone(room.AllowedMentions), func(m channel.AllowedMention) bool {
		return !slices.Contains(p.Mentions, m.ID)
	})
	ref, err := s.poster.Post(ctx, room, channel.Message{
		Event: channel.EventNotice, RunID: p.Run, Agent: p.Agent, Scope: p.Scope,
		Link: s.baseURL + "/runs/" + string(p.Run), NoticeText: string(words),
	})
	if err != nil {
		return s.retry(ctx, p, err)
	}
	if err := s.queue.Posted(ctx, p.Run, p.Key, ref, s.clock.Now()); err != nil {
		return channel.WrapError(channel.CodeDeliveryFailed, fmt.Errorf("notify: record the post: %w", err))
	}
	return nil
}

// retry records a failed post at the time it failed, which the schedule's
// next attempt is measured from.
func (s *Sweeper) retry(ctx context.Context, p Pending, cause error) error {
	code := channel.FailureCodes(cause)[0]
	if err := s.queue.Failed(ctx, p.Run, p.Key, code, s.clock.Now()); err != nil {
		return errors.Join(cause, err)
	}
	return cause
}

func (s *Sweeper) stop(ctx context.Context, p Pending, code string) error {
	if err := s.queue.Stopped(ctx, p.Run, p.Key, code, s.clock.Now()); err != nil {
		return err
	}
	return channel.NewError(code, "notify: notice ended unsent")
}
