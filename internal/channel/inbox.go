package channel

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/fuseone/agents/internal/domain"
	"github.com/jackc/pgx/v5/pgxpool"
)

/*
Asks that arrived from a conversation, written down before they are
acknowledged.

A channel wants an answer in seconds and retries what it does not get, so a run
cannot be opened on the request that delivers the ask. Moving the work off the
request only solves the retry: between acknowledging and opening there is a
window, and a process that dies inside it has told the sender the ask arrived
and holds no record that it did. The sender is satisfied and the question is
gone.

So the order is: verify, write, commit, acknowledge. This is that write, and it
is the piece most likely to be skipped for looking like plumbing.
*/

// Arrival is one ask, as it came off the wire.
type Arrival struct {
	Channel string
	// ConnectionScope is the scope of the connection the event arrived on, as
	// the door or the socket session that received it held it (NT-019). Zero
	// carries nothing.
	ConnectionScope domain.Scope
	Conversation    string
	// EventID is the sender's own identifier for this delivery. Theirs and not
	// ours, because the sender is the only party who knows that two deliveries
	// are the same delivery.
	EventID string
	// Message is what the channel calls the message somebody typed. Separate
	// from EventID because they are separate things: one names a delivery and
	// repeats on retry, the other names what was said and is what a thread is
	// keyed by.
	Message string

	/*
		The ask as the platform understands it, read by the door.

		The door is the only layer that knows a vendor's shape and it has
		already read the message by the time it writes the row. Leaving the
		consumer to parse the payload again would give Slack's format a second
		reader, and a second reader of a format is where the two readings start
		to disagree.
	*/
	AskedBy string
	Text    string
	// Thread is where an answer belongs: the parent when the ask came inside
	// one, the message itself when it started one.
	Thread string
	// Agent and RunAs are set only for a watched message. A mention leaves
	// them empty because the person chose the agent in the text and authority
	// comes from the account binding.
	Agent  domain.AgentID
	RunAs  domain.UserID
	Source Source
	// Ticket is the routing decision made before the sender was acknowledged.
	// It is persisted so a later worker never reinterprets the same event under
	// configuration that changed after receipt.
	Ticket *TicketIntent

	// Payload is what actually arrived. It is what the digest is of, and what
	// an auditor reads when they want the thing itself rather than what we
	// made of it.
	Payload []byte
}

/*
Claimed is an ask this consumer holds, and the proof that it does.

The owner travels with the ask rather than being remembered by the caller,
because settling is where it matters and a caller that has to pass it
separately is a caller that will pass the wrong one. A lease with a holder that
nothing checks at the end is a lease in name: worker-1's lease lapses, worker-2
takes the ask, and worker-1 — still running, still holding what it read —
settles it and replies. The row was pending, so it succeeded.

That is the duplicated attention the claim exists to prevent, arriving through
the claim itself.
*/
type Claimed struct {
	Arrival
	Owner         string
	RunID         domain.RunID
	ClaimAttempts int
	PendingNotice string
	// Detail is what was decided about this ask, for a debt being delivered.
	// Empty while the ask is still pending: there is nothing decided yet.
	Detail string
}

// Inbox is where an ask waits between arriving and being opened.
type Inbox struct{ pool *pgxpool.Pool }

func NewInbox(pool *pgxpool.Pool) *Inbox { return &Inbox{pool: pool} }

/*
Receive writes an ask down and answers whether it is new.

A redelivery is not an error and not a second ask: the insert conflicts, and
false comes back so the caller acknowledges without queueing anything. Every
sender in existence redelivers, and a channel that opened a second run for the
same message would be a channel nobody could use twice.
*/
func (i *Inbox) Receive(ctx context.Context, a Arrival) (fresh bool, err error) {
	if a.Ticket != nil && !a.Ticket.Valid() {
		return false, errors.New("channel: incomplete ticket intent")
	}
	sum := sha256.Sum256(a.Payload)
	var ticketIntent []byte
	if a.Ticket != nil {
		ticketIntent, err = json.Marshal(a.Ticket)
		if err != nil {
			return false, fmt.Errorf("channel: encode ticket intent: %w", err)
		}
	}

	tag, err := i.pool.Exec(ctx, `
		insert into channel_inbox
			(channel, conversation, event_id, message, asked_by, text, thread,
			 agent, run_as, source, payload, digest, ticket_intent,
			 connection_company, connection_area)
		values ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15)
		on conflict (channel, conversation, event_id) do nothing`,
		a.Channel, a.Conversation, a.EventID, a.Message,
		a.AskedBy, a.Text, a.Thread, a.Agent, a.RunAs, a.Source, a.Payload,
		"sha256:"+hex.EncodeToString(sum[:8]), nullableJSON(ticketIntent),
		string(a.ConnectionScope.Company), string(a.ConnectionScope.Area))
	if err != nil {
		return false, fmt.Errorf("channel: receive %s: %w", a.EventID, err)
	}
	return tag.RowsAffected() == 1, nil
}

/*
Claim takes asks nobody else is working on.

Listing what is pending and acting on it is not a claim. Two consumers read the
same row, both open a run and both reply, and the person who asked is answered
twice by an agent that ran twice. The opener's idempotency key would catch the
duplicate *run* — and the second reply, the second refusal and the second entry
in the record are not runs, and it catches none of them.

A lease with an owner, which is the shape the run queue already uses. An
expired lease is claimable again: a consumer that dies stops renewing and the
next sweep picks the ask up, so there is no reaper to write and none to forget.

Oldest first, because an ask that arrived earlier was asked earlier and
answering out of order in a conversation reads as the platform ignoring
somebody.
*/
func (i *Inbox) Claim(
	ctx context.Context, owner string, lease time.Duration, limit int,
) ([]Claimed, error) {
	return i.claim(ctx, owner, lease, limit, `
		status = 'pending' and not (
			pending_notice <> '' and pending_notice_answered_at is null
		)`, true)
}

// Finished takes opened asks whose runs finished and whose answer has not been
// said back to the conversation that asked.
func (i *Inbox) Finished(
	ctx context.Context, owner string, lease time.Duration, limit int,
) ([]Claimed, error) {
	return i.claim(ctx, owner, lease, limit, `
		status = 'opened' and answer_due and answered_at is null and run_id <> ''
		and ticket_intent is null
		and exists (
			select 1 from runs
			where runs.run_id = channel_inbox.run_id
			  and runs.phase = 'finished'
			  and not runs.simulated
		)`, false)
}

// claim takes rows matching a state, leases them, and hands them back.
//
// The state is a literal in the two callers above and never a caller's string:
// this builds SQL, and a predicate that could arrive from anywhere is an
// injection with a comment explaining that it cannot be.
func (i *Inbox) claim(
	ctx context.Context, owner string, lease time.Duration, limit int, state string,
	countAttempt bool,
) ([]Claimed, error) {
	attempt := ""
	if countAttempt {
		attempt = ", claim_attempts = channel_inbox.claim_attempts + 1"
	}
	/*
		A materialised CTE, and the limit is the reason.

		Written as `where (...) in (select ... limit $3 for update skip
		locked)`, the limit is not a promise. The planner may run that subquery
		once per outer row, and with `skip locked` each run returns a different
		one — so a sweep asked for a single ask claimed every ask that was
		waiting. It depends on the plan, which depends on the statistics, which
		is why it passed in isolation and failed in a full suite: the shape
		that breaks it is the shape a bigger table invites.

		`as materialized` says run it once. The join then updates exactly the
		rows it picked, and a sweep told to take twenty takes twenty.
	*/
	rows, err := i.pool.Query(ctx, `
		with picked as materialized (
			select channel, conversation, event_id from channel_inbox
			where (`+state+`)
			  and (leased_until is null or leased_until <= now())
			order by at
			limit $3
			for update skip locked
		)
		update channel_inbox set
			leased_until = now() + $2::interval,
			lease_owner  = $1`+attempt+`
		from picked
		where channel_inbox.channel = picked.channel
		  and channel_inbox.conversation = picked.conversation
		  and channel_inbox.event_id = picked.event_id
		returning channel_inbox.channel, channel_inbox.conversation,
		          channel_inbox.event_id, channel_inbox.message,
		          channel_inbox.asked_by, channel_inbox.text,
		          channel_inbox.thread, channel_inbox.agent,
		          channel_inbox.run_as, channel_inbox.source,
		          channel_inbox.payload, channel_inbox.ticket_intent,
		          channel_inbox.detail, channel_inbox.run_id,
		          channel_inbox.claim_attempts, channel_inbox.pending_notice,
		          channel_inbox.connection_company, channel_inbox.connection_area`,
		owner, lease.String(), limit)
	if err != nil {
		return nil, fmt.Errorf("channel: claim from the inbox: %w", err)
	}
	defer rows.Close()

	var out []Claimed
	for rows.Next() {
		var a Arrival
		var detail string
		var run string
		var ticketIntent []byte
		var claimAttempts int
		var pendingNotice string
		if err := rows.Scan(&a.Channel, &a.Conversation, &a.EventID, &a.Message,
			&a.AskedBy, &a.Text, &a.Thread, &a.Agent, &a.RunAs, &a.Source,
			&a.Payload, &ticketIntent, &detail, &run, &claimAttempts, &pendingNotice,
			&a.ConnectionScope.Company, &a.ConnectionScope.Area); err != nil {
			return nil, err
		}
		if len(ticketIntent) > 0 {
			var intent TicketIntent
			if err := json.Unmarshal(ticketIntent, &intent); err != nil || !intent.Valid() {
				return nil, fmt.Errorf("channel: read ticket intent for %s", a.EventID)
			}
			a.Ticket = &intent
		}
		if pendingNotice != "" {
			detail = pendingNotice
		}
		out = append(out, Claimed{
			Arrival: a, Owner: owner, RunID: domain.RunID(run), Detail: detail,
			ClaimAttempts: claimAttempts, PendingNotice: pendingNotice,
		})
	}
	return out, rows.Err()
}

const ticketExecutionWaitingNotice = "Your correction is saved. It will start after the ticket's current execution is resolved; do not resend it."

// TicketWaiting records a reply debt without settling the ticket event. The
// revision already exists and must still open later, so turning this into a
// refusal would acknowledge the message by permanently stranding its revision.
func (i *Inbox) TicketWaiting(ctx context.Context, c Claimed) error {
	tag, err := i.pool.Exec(ctx, `
		update channel_inbox
		set pending_notice = $5, pending_notice_answered_at = null,
		    leased_until = null, lease_owner = ''
		where channel = $1 and conversation = $2 and event_id = $3
		  and status = 'pending' and lease_owner = $4 and ticket_intent is not null
		  and claim_attempts >= 3 and pending_notice = ''`,
		c.Channel, c.Conversation, c.EventID, c.Owner, ticketExecutionWaitingNotice)
	if err != nil {
		return fmt.Errorf("channel: defer ticket %s: %w", c.EventID, err)
	}
	if tag.RowsAffected() == 0 {
		return fmt.Errorf("%w: %s", ErrNotClaimed, c.EventID)
	}
	return nil
}

func nullableJSON(value []byte) any {
	if len(value) == 0 {
		return nil
	}
	return value
}

// Opened records which run an ask became.
func (i *Inbox) Opened(ctx context.Context, c Claimed, run string, at time.Time) error {
	return i.settle(ctx, c, settled{Status: "opened", Run: run, AnswerDue: true}, at)
}

// OpenedTicket records a run without scheduling the model's closing prose as
// a channel answer. Governed tickets publish their code-owned final outcome;
// forwarding the model answer would make success wording and secret hygiene a
// property of a prompt.
func (i *Inbox) OpenedTicket(ctx context.Context, c Claimed, run string, at time.Time) error {
	return i.settle(ctx, c, settled{Status: "opened", Run: run}, at)
}

// ErrNotClaimed means this ask is somebody else's now: already settled, or
// reclaimed after this consumer's lease lapsed.
//
// Reported rather than swallowed. A consumer that carries on after losing its
// claim is the second reply this whole mechanism exists to prevent, and it is
// the only warning it will get.
var ErrNotClaimed = errors.New("channel: this ask is not ours to settle")

/*
Refused records that an ask became nothing, and why.

Kept rather than deleted. "Somebody mentioned an agent that cannot be started
here" is exactly what an operator needs when the person says nothing happened,
and a row removed on refusal makes that conversation unanswerable — the ask is
gone and the platform has no memory of ever having been asked.
*/
func (i *Inbox) Refused(ctx context.Context, c Claimed, r Refusal, at time.Time) error {
	return i.settle(ctx, c, refusedAs(r), at)
}

// Handled settles a ticket event that intentionally opens no run and owes no
// reply: an addressing instruction, or prose from somebody who owns neither
// the request nor the configured addressing source.
func (i *Inbox) Handled(ctx context.Context, c Claimed, reason string, at time.Time) error {
	return i.settle(ctx, c, settled{
		Status: "handled", Detail: reason, Reason: reason, Answered: true,
	}, at)
}

// Answered marks a refusal or a pending ticket notice as said.
//
// Owner-checked like every other settle: a consumer that lost the debt must not
// record somebody else's delivery. And conditioned on the row being a refusal,
// because Claimed serves both an ask and a debt — the table defends its own
// shape rather than trusting every caller to have kept the two apart.
func (i *Inbox) Answered(ctx context.Context, c Claimed, at time.Time) error {
	tag, err := i.pool.Exec(ctx, `
		update channel_inbox
		set answered_at = case when status = 'refused' then $5 else answered_at end,
		    pending_notice_answered_at = case when status = 'pending' then $5
		                                      else pending_notice_answered_at end,
		    leased_until = null, lease_owner = ''
		where channel = $1 and conversation = $2 and event_id = $3
		  and lease_owner = $4 and (
		      (status = 'refused' and answered_at is null) or
		      (status = 'pending' and pending_notice <> '' and
		       pending_notice_answered_at is null)
		  )`,
		c.Channel, c.Conversation, c.EventID, c.Owner, at.UTC())
	if err != nil {
		return fmt.Errorf("channel: mark %s answered: %w", c.EventID, err)
	}
	if tag.RowsAffected() == 0 {
		return fmt.Errorf("%w: %s", ErrNotClaimed, c.EventID)
	}
	return nil
}

// FinishedAnswered marks a finished run's closing answer as said.
//
// Same owner check as refusals. This is a second debt carried by the same ask:
// the run opened first, did its work later, and only then is the person owed
// the final answer in the thread where they asked.
func (i *Inbox) FinishedAnswered(ctx context.Context, c Claimed, at time.Time) error {
	tag, err := i.pool.Exec(ctx, `
		update channel_inbox
		set answered_at = $5, answer_due = false, leased_until = null, lease_owner = ''
		where channel = $1 and conversation = $2 and event_id = $3
		  and lease_owner = $4 and status = 'opened' and answered_at is null`,
		c.Channel, c.Conversation, c.EventID, c.Owner, at.UTC())
	if err != nil {
		return fmt.Errorf("channel: mark %s finished answer delivered: %w", c.EventID, err)
	}
	if tag.RowsAffected() == 0 {
		return fmt.Errorf("%w: %s", ErrNotClaimed, c.EventID)
	}
	return nil
}

// settled is what a settle writes. A struct because the row has more parts
// than a parameter list should carry, and because two of them are easy to
// swap: `detail` and `reason` are both strings, and a caller that transposed
// them would tell the person a code and the operator a sentence.
type settled struct {
	Status    string
	Detail    string
	Reason    string
	Run       string
	Answered  bool
	AnswerDue bool
}

/*
settle closes an ask, and only one this consumer still holds.

Pending *and* ours. Status alone is not enough: a lease that lapsed leaves the
row pending, so the consumer that lost it would close the ask the consumer that
took over is working on — and then reply. Both conditions, and the row count
checked afterwards, because a settle that quietly did nothing is a consumer
that believes it finished.
*/
func (i *Inbox) settle(ctx context.Context, c Claimed, s settled, at time.Time) error {
	return settleThrough(ctx, i.pool, c, s, at)
}

// settleThrough is settle on whatever runs the statement: the pool, or the transaction
// that closes the ask's key with it (NT-026).
func settleThrough(ctx context.Context, through execer, c Claimed, s settled, at time.Time) error {
	var answered *time.Time
	if s.Answered {
		when := at.UTC()
		answered = &when
	}
	tag, err := through.Exec(ctx, `
		update channel_inbox
		set status = $5, detail = $6, run_id = $7, at = $8, reason = $9,
		    answered_at = $10, answer_due = $11, leased_until = null, lease_owner = ''
		where channel = $1 and conversation = $2 and event_id = $3
		  and status = 'pending' and lease_owner = $4`,
		c.Channel, c.Conversation, c.EventID, c.Owner,
		s.Status, s.Detail, s.Run, at.UTC(), s.Reason, answered, s.AnswerDue)
	if err != nil {
		return fmt.Errorf("channel: settle %s: %w", c.EventID, err)
	}
	if tag.RowsAffected() == 0 {
		return fmt.Errorf("%w: %s", ErrNotClaimed, c.EventID)
	}
	return nil
}

// Via is the connection this arrival came through, with the scope it was
// received under.
func (a Arrival) Via() Via { return Via{Name: a.Channel, Scope: a.ConnectionScope} }
