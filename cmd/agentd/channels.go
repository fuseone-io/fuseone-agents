package main

import (
	"context"
	"log/slog"
	"time"

	"github.com/fuseone/agents/internal/admin"
	"github.com/fuseone/agents/internal/auth"
	"github.com/fuseone/agents/internal/channel"
	"github.com/fuseone/agents/internal/channel/connect"
	"github.com/fuseone/agents/internal/engine"
	"github.com/fuseone/agents/internal/spec"
	"github.com/fuseone/agents/internal/ticket"
	"github.com/fuseone/agents/internal/worker"
)

// channelSweep is how often runs report to their conversations.
//
// Short, because the thing it announces is a run waiting on a person and every
// minute of that is a minute somebody is not being asked. Cheap enough to be
// short: the query answers from an index and finds nothing on most passes.
const channelSweep = 30 * time.Second

// reportToChannels tells the conversations configured for a scope what its runs
// are doing.
//
// Outbound only, and that is the whole of stage one (NT-005 §7). Nothing a
// conversation says reaches this process; the message even links to the console
// rather than offering a button, because a button would promise an inbound
// surface that does not exist yet.

/*
reporterParts is everything the announcement needs, named.

Assembled in its own function so the assembly can be tested. Written inline, a
dependency dropped from the chain — the agent's own approval policy, say — turns
the feature off in the worker while every test that builds its own reporter
stays green: the tests would be proving that a reporter *they* wired obeys an
owner, which nobody deploys.
*/
type reporterParts struct {
	reports     channel.Reports
	deliveries  channel.Deliveries
	rooms       channel.Conversations
	poster      channel.Poster
	approvers   channel.Approvers
	accounts    channel.Accounts
	policies    channel.Approvals
	connections channel.Connections
	tickets     ticket.ApprovalRoutes
	outcomes    channel.Outcomes
	content     engine.ContentStore
	baseURL     string
}

/*
reporterPartsFor is where every dependency is chosen.

Its own function so a test can look at what the process supplies. Written inline
at the call site, a part left out — the agent's own approval policy, the
connections it may speak from — turns the feature off in the worker while every
test that assembles a reporter of its own stays green, including the one that
asks whether the assembly obeys an owner.
*/
func reporterPartsFor(p *workerParts, baseURL string) reporterParts {
	store, deliveries := p.settings, channel.NewPostgres(p.configPool)
	return reporterParts{
		reports:    deliveries,
		deliveries: deliveries,
		rooms:      channel.NewConfigured(store),
		poster:     channel.NewRouter(connect.New(store)),
		approvers:  auth.NewPostgres(p.configPool),
		// Reads where people are reachable, and cannot configure anything: the
		// type it holds has no method that does.
		accounts:    admin.NewChannelFacts(p.configPool, store),
		policies:    spec.NewRegistry(p.configPool),
		connections: channel.NewConfigured(store),
		tickets:     ticket.NewPostgres(p.configPool),
		// A finished announcement carries the run's own answer, when nobody
		// asked: the same store that lists unreported runs resolves outcomes,
		// and the content store turns the reference into words.
		outcomes: deliveries,
		content:  p.content,
		baseURL:  baseURL,
	}
}

func announcingReporter(parts reporterParts) *channel.Reporter {
	return channel.NewReporter(
		parts.reports, parts.rooms, parts.poster, time.Now, slog.Default(),
	).WithDeliveries(parts.deliveries).WithBaseURL(parts.baseURL).
		// Who may decide, and where to reach them. Both are read once per
		// sweep and neither grants anything: the button is checked by the
		// console's own path wherever it is pressed.
		WithDirectApprovals(parts.approvers, parts.accounts).
		// And what each agent's owner asked for, read from the version the run
		// pinned. Without this an agent that asked is simply not obeyed, which
		// is what an installation running an older worker gets.
		WithOwnerApprovals(parts.policies, parts.connections).
		WithTicketApprovals(parts.tickets).
		// The run's own answer, on a finished announcement nobody asked for.
		// Without these ports the card of every earlier release is announced
		// unchanged.
		WithOutcomes(parts.outcomes, parts.content)
}
func reportToChannels(
	ctx context.Context, p *workerParts, baseURL string, metrics *worker.MetricsRegistry,
) {
	store, deliveries := p.settings, channel.NewPostgres(p.configPool)
	reporter := announcingReporter(reporterPartsFor(p, baseURL))

	// The cards the announcements left behind. A separate loop because it
	// answers a different question — what is still asking, rather than what
	// has not been said — and because a decision taken in the console reaches
	// no channel code at all, so nothing else would ever close its cards.
	go closeAnsweredCards(ctx, deliveries, connect.New(store), baseURL, metrics)

	ticker := time.NewTicker(channelSweep)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			sent, err := reporter.Sweep(ctx, 50)
			recordChannelSweep(metrics, channel.MetricTaskAnnouncements, sent, err)
			if err != nil {
				// Logged and continued. One conversation the bot was removed
				// from must not stop the sweep that still reaches the others,
				// and the symptom of that failure is silence — which is the
				// hardest thing to notice.
				slog.Error("some runs could not be announced", "err", err)
			}
			if sent > 0 {
				slog.Info("runs announced to channels", "messages", sent)
			}
		}
	}
}

/*
The two halves of an inbound ask, each on its own clock.

Opening and answering are separate sweeps because they fail differently. A
conversation the bot was removed from must not hold up the runs other people
are waiting on, and a slow vendor answering fifty refusals must not delay the
next ask by the length of its own timeout.

They share one consumer, which holds nothing that changes after it is wired,
and one owner name — the claims are told apart by the state they take, never by
who took them.
*/

// askSweep is how often an ask that arrived becomes a run. Short: somebody
// typed a question and is watching the conversation for an answer.
const askSweep = 5 * time.Second

// askAnswer is how often refusals nobody has been told about go out. Slower
// than opening, because it is the second-best outcome by definition and every
// pass of it costs a call to somebody else's API.
const askAnswer = 10 * time.Second

// askFinishedAnswer is how often successful runs opened from a channel say
// their final answer back in the thread that asked. Separate from askAnswer:
// refusals and outcomes fail differently and neither should hold the other.
const askFinishedAnswer = 10 * time.Second

/*
askLease is how long one consumer holds an ask before another may take it.

Longer than opening takes and far shorter than a person's patience. Too short
and two workers open the same ask — which the idempotency key survives, and
which still costs two of everything. Too long and an ask claimed by a process
that died waits out the lease before anybody else may try.

It bounds a second thing now, and the second is the one to be careful with: a
correspondent's reserved ceiling slot lives exactly as long as the lease on the
ask holding it. That is deliberate — one expiry rather than two answers to "is
anybody still working on this" — but it means a lease shorter than the time to
open a run releases the slot while the run is still being opened, and the
ceiling admits one more than it should. Bounded, self-correcting and still
wrong, so the rule is: this stays comfortably above how long opening takes.
*/
const askLease = time.Minute

// consumeAsks turns what arrived in a conversation into runs, and says why
// when it will not (NT-005 stage 3).
func (p *workerParts) consumeAsks(ctx context.Context, owner string, metrics *worker.MetricsRegistry) {
	pool := p.configPool
	configured := channel.NewConfigured(p.settings)
	drivers := connect.New(p.settings)
	people := admin.NewChannelFacts(pool, p.settings)
	tickets := ticket.NewPostgres(pool)
	consumer := channel.NewConsumer(channel.NewInbox(pool), owner, slog.Default()).
		With(
			configured,                      // which scope a conversation speaks for
			p.registry,                      // what could be started there
			p.registry,                      // and which of those agreed to be
			channel.NewPostgres(pool),       // what a thread is about
			channel.FromTrigger(p.opener()), // the same pauses and stops as a schedule
			drivers,                         // and the bot that says it back
		).
		WithOutcomes(channel.NewPostgres(pool), p.content).
		WithThreadContext(configured, drivers).
		WithAttachments(configured, drivers).
		Binding(people.PrincipalFor).
		WithTickets(channel.NewTicketHandler(
			tickets, p.durable, channel.FromTrigger(p.opener()),
			people, admin.NewTicketAddresses(p.settings), auth.NewPostgres(pool),
			p.store, time.Now,
		).WithThreads(drivers))
	go channelSweepLoop(ctx, askSweep, channel.MetricTaskAsksOpened, "asks opened", metrics, func() (int, error) {
		return consumer.Sweep(ctx, askLease, 20)
	})
	go channelSweepLoop(ctx, askAnswer, channel.MetricTaskRefusalsDelivered, "refusals delivered", metrics, func() (int, error) {
		return consumer.Answer(ctx, askLease, 20)
	})
	go channelSweepLoop(ctx, askFinishedAnswer, channel.MetricTaskAnswersDelivered, "answers delivered", metrics, func() (int, error) {
		return consumer.AnswerFinished(ctx, askLease, 20)
	})
	consumeTicketOutcomes(ctx, p, owner, metrics, tickets, drivers)
	consumeTicketReviewRooms(ctx, owner, metrics, tickets, drivers)
}

/*
sweep runs one of them until the worker stops.

Failures are logged and the loop continues, for the reason the reporter's does:
one unreachable conversation must not silence the rest, and the symptom of that
failure would be silence — the hardest thing to notice.
*/
func sweep(ctx context.Context, every time.Duration, did string, pass func() (int, error)) {
	sweepObserved(ctx, every, "", did, nil, pass)
}

func channelSweepLoop(
	ctx context.Context, every time.Duration, task, did string,
	metrics *worker.MetricsRegistry, pass func() (int, error),
) {
	sweepObserved(ctx, every, task, did, metrics, pass)
}

func sweepObserved(
	ctx context.Context, every time.Duration, task, did string,
	metrics *worker.MetricsRegistry, pass func() (int, error),
) {
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			n, err := pass()
			recordChannelSweep(metrics, task, n, err)
			if err != nil {
				slog.Error("a channel sweep did not finish", "doing", did, "err", err)
			}
			if n > 0 {
				slog.Info(did, "count", n)
			}
		}
	}
}

func recordChannelSweep(metrics *worker.MetricsRegistry, task string, items int, err error) {
	if metrics == nil {
		return
	}
	if err != nil {
		metrics.ChannelSweep(task, channel.MetricResultError, items)
		for _, code := range channel.FailureCodes(err) {
			metrics.ChannelFailure(task, code)
		}
		return
	}
	metrics.ChannelSweep(task, channel.MetricResultOK, items)
}

/*
closeAnsweredCards rewrites approval cards whose question has been settled.

Every copy of a card is still offering to answer once somebody decides, and
pressing one of them is refused with a conflict — correct, and a card that says
a run is waiting when it is not. This reads state rather than following a
decision, because a decision taken in the console never reaches any channel
code, and a hook there would leave those cards live for ever.
*/
func closeAnsweredCards(
	ctx context.Context, cards *channel.Postgres, drivers channel.Drivers,
	baseURL string, metrics *worker.MetricsRegistry,
) {
	closer := channel.NewCloser(cards, channel.NewRouterEditor(drivers),
		time.Now, slog.Default()).WithBaseURL(baseURL)

	ticker := time.NewTicker(channelSweep)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			closed, err := closer.Sweep(ctx, 50)
			recordChannelSweep(metrics, channel.MetricTaskCardsClosed, closed, err)
		}
	}
}
