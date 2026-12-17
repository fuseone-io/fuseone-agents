package main

import (
	"log/slog"
	"time"

	"github.com/fuseone/agents/internal/admin"
	"github.com/fuseone/agents/internal/auth"
	"github.com/fuseone/agents/internal/channel"
	"github.com/fuseone/agents/internal/channel/connect"
	"github.com/fuseone/agents/internal/engine"
	"github.com/fuseone/agents/internal/spec"
	"github.com/fuseone/agents/internal/ticket"
)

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
	turns       channel.Turns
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
		// Every worker replica sweeps; the turn is what lets only one of them
		// post a given pass.
		turns:     deliveries,
		rooms:     channel.NewConfigured(store),
		poster:    channel.NewRouter(connect.New(store)),
		approvers: auth.NewPostgres(p.configPool),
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
	).WithDeliveries(parts.deliveries).WithTurns(parts.turns).
		WithBaseURL(parts.baseURL).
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
