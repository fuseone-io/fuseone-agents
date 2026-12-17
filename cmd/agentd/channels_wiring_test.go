package main

import (
	"context"
	"github.com/fuseone/agents/internal/engine"
	"testing"
	"time"

	"github.com/fuseone/agents/internal/channel"
	"github.com/fuseone/agents/internal/domain"
)

/*
The reporter this process builds obeys what an agent's owner asked for.

Every test of that behaviour builds its own reporter, so all of them stay green
while the worker wires something else — they prove that a reporter *they*
assembled obeys an owner, which nobody deploys. Dropping the policy from the
chain here turns the feature off in production and breaks nothing that is
watched.

So this one asks the assembly the process actually uses. It is a wiring test and
looks like one: fakes for everything, one parked run, and the question is
whether a private message goes out at all.
*/
func TestAnnouncingReporter_obeysTheAgentsOwnApprovalPolicy(t *testing.T) {
	t.Parallel()
	parked := channel.Report{
		RunID: "run-1", AgentID: "triage", Version: "v1",
		Event: channel.EventParked, AtSeq: 4, AwaitingDecision: true,
		Scope: domain.Scope{Company: "acme", Area: "ops"},
		At:    time.Now(),
	}
	posts := &postSpy{}

	reporter := announcingReporter(reporterParts{
		reports:     onePending{report: parked},
		deliveries:  rememberedDeliveries{},
		rooms:       noRooms{},
		poster:      posts,
		approvers:   fixedApprovers{"usr_ana"},
		accounts:    boundAccounts{"usr_ana": "U-ana"},
		policies:    askingPolicy{},
		connections: oneWorkspace{},
	})

	if _, err := reporter.Sweep(context.Background(), 10); err != nil {
		t.Fatalf("Sweep: %v", err)
	}
	if len(posts.to) != 1 || posts.to[0] != "U-ana" {
		t.Fatalf("posted to %v, want the decider told privately", posts.to)
	}
}

/*
And it waits its turn among the worker's replicas.

Every replica runs this sweep on the same clock, and two inside one pass post
every card twice. The turn is what keeps them apart, and a reporter assembled
without it sweeps on every replica regardless — so a turn somebody else holds
must leave this one silent.
*/
func TestAnnouncingReporter_turnHeldElsewhere_saysNothing(t *testing.T) {
	t.Parallel()
	parked := channel.Report{
		RunID: "run-1", AgentID: "triage", Version: "v1",
		Event: channel.EventParked, AtSeq: 4, AwaitingDecision: true,
		Scope: domain.Scope{Company: "acme", Area: "ops"},
		At:    time.Now(),
	}
	posts := &postSpy{}

	reporter := announcingReporter(reporterParts{
		reports:     onePending{report: parked},
		deliveries:  rememberedDeliveries{},
		rooms:       noRooms{},
		poster:      posts,
		approvers:   fixedApprovers{"usr_ana"},
		accounts:    boundAccounts{"usr_ana": "U-ana"},
		policies:    askingPolicy{},
		connections: oneWorkspace{},
		turns:       turnTaken{},
	})

	if _, err := reporter.Sweep(context.Background(), 10); err != nil {
		t.Fatalf("Sweep: %v", err)
	}
	if len(posts.to) != 0 {
		t.Fatalf("posted to %v while another replica held the turn", posts.to)
	}
}

// turnTaken is another replica mid-pass.
type turnTaken struct{}

func (turnTaken) Exclusively(context.Context, func(context.Context) error) (bool, error) {
	return false, nil
}

type onePending struct{ report channel.Report }

func (o onePending) Unreported(context.Context, time.Time, int) ([]channel.Report, error) {
	return []channel.Report{o.report}, nil
}
func (onePending) Reported(context.Context, channel.Report, time.Time) error { return nil }

type rememberedDeliveries struct{}

func (rememberedDeliveries) Record(context.Context, channel.Delivery) error { return nil }
func (rememberedDeliveries) RecordFailure(context.Context, channel.DeliveryFailure) error {
	return nil
}
func (rememberedDeliveries) RecordFailures(context.Context, []channel.DeliveryFailure) error {
	return nil
}
func (rememberedDeliveries) Delivered(context.Context, channel.Announcement) (bool, error) {
	return false, nil
}

type noRooms struct{}

func (noRooms) For(context.Context, domain.Scope) ([]channel.Conversation, error) {
	return nil, nil
}

type postSpy struct{ to []string }

func (p *postSpy) Post(
	_ context.Context, c channel.Conversation, _ channel.Message,
) (string, error) {
	p.to = append(p.to, c.ID)
	return "1.1", nil
}

type fixedApprovers []domain.UserID

func (f fixedApprovers) DecidersIn(ctx context.Context, s domain.Scope) ([]domain.UserID, error) {
	return f.ApproversIn(ctx, s)
}

func (f fixedApprovers) ApproversIn(context.Context, domain.Scope) ([]domain.UserID, error) {
	return f, nil
}

type boundAccounts map[domain.UserID]string

func (b boundAccounts) AccountsOn(
	_ context.Context, _ string, who []domain.UserID,
) (map[domain.UserID]string, error) {
	out := map[domain.UserID]string{}
	for _, one := range who {
		if account, bound := b[one]; bound {
			out[one] = account
		}
	}
	return out, nil
}

type askingPolicy struct{}

func (askingPolicy) ApprovalPolicy(
	context.Context, domain.AgentID, domain.VersionID,
) (domain.ApprovalPolicy, error) {
	return domain.ApprovalPolicy{Direct: true}, nil
}

type oneWorkspace struct{}

func (oneWorkspace) EnabledConnections(context.Context) ([]string, error) {
	return []string{"acme-slack"}, nil
}

/*
And the process supplies every one of them.

The test above asks the assembly, with parts a test chose. That leaves the
choosing itself uncovered: a dependency dropped where the process picks them —
the agent's approval policy, the connections it may speak from — turns the
feature off in the worker, and a reporter assembled from a test's own parts goes
on obeying an owner in every test there is.

Constructed rather than run: none of these touches a database to exist, and what
is being asked is whether anybody remembered to name it.
*/
func TestReporterPartsFor_namesEveryDependency(t *testing.T) {
	t.Parallel()
	parts := reporterPartsFor(&workerParts{content: engine.NewMemoryContent()},
		"https://agents.example.com")

	for _, one := range []struct {
		what    string
		missing bool
	}{
		{"what has not been announced", parts.reports == nil},
		{"what has been delivered", parts.deliveries == nil},
		{"a turn among the worker's replicas", parts.turns == nil},
		{"the rooms that hear", parts.rooms == nil},
		{"something to post with", parts.poster == nil},
		{"who may decide", parts.approvers == nil},
		{"where they are reachable", parts.accounts == nil},
		{"what each agent's owner asked for", parts.policies == nil},
		{"which workspaces it may speak from", parts.connections == nil},
		{"where ticket approvals belong", parts.tickets == nil},
		{"the runs' own answers", parts.outcomes == nil},
		{"the store that turns an answer reference into words", parts.content == nil},
		{"a link back to the run", parts.baseURL == ""},
	} {
		if one.missing {
			t.Errorf("the worker builds its reporter without %s", one.what)
		}
	}
}
