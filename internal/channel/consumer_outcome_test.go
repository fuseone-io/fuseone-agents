package channel_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/fuseone/agents/internal/channel"
	"github.com/fuseone/agents/internal/domain"
	"github.com/fuseone/agents/internal/ledger"
	"github.com/fuseone/agents/internal/testdb"
)

/*
NT-026: an ask ends opened or refused, never both. A refusal closes the ask's key in the
transaction that settles it, and a worker that finds the key already holds an outcome
follows it: a run's key settles the ask as opened, a closed key as a silent duplicate.
*/

type settledRow struct {
	status, reason, run string
	answered            bool
}

func settledOf(t *testing.T, eventID string) settledRow {
	t.Helper()
	var row settledRow
	err := testdb.Pool(t).QueryRow(t.Context(), `
		select status, reason, coalesce(run_id, ''), answered_at is not null
		from channel_inbox where event_id = $1`, eventID).Scan(&row.status, &row.reason, &row.run, &row.answered)
	if err != nil {
		t.Fatalf("read the ask %s: %v", eventID, err)
	}
	return row
}

func keys(t *testing.T) *ledger.Postgres {
	t.Helper()
	return ledger.NewPostgres(testdb.Pool(t))
}

func sweepAndAnswer(t *testing.T, c *channel.Consumer) {
	t.Helper()
	if _, err := c.Sweep(t.Context(), time.Minute, 10); err != nil {
		t.Fatalf("Sweep: %v", err)
	}
	if _, err := c.Answer(t.Context(), time.Minute, 10); err != nil {
		t.Fatalf("Answer: %v", err)
	}
}

func openedByAnotherWorker(t *testing.T, p *consumerParts, run domain.RunID) {
	t.Helper()
	opening := domain.Step{
		RunID: run, Kind: domain.StepRunStarted, Scope: domain.Scope{Company: "acme", Area: "ops"},
		AgentID: "triagem", VersionID: "v1", OnBehalfOf: "usr_ana",
		IdemKey: channel.AskKey(p.arrival), At: time.Now(),
	}
	if _, err := keys(t).Append(t.Context(), opening); err != nil {
		t.Fatalf("open the run another worker opened: %v", err)
	}
}

func TestSweep_aRefusal_closesTheAsksKey(t *testing.T) {
	c, parts := consumerWith(t, "<@U07BOT> triagem algo", func(p *consumerParts) { p.bound = false })
	sweepAndAnswer(t, c)
	if got := settledOf(t, parts.arrival.EventID); got.status != "refused" || got.reason != "unbound" {
		t.Fatalf("settled %+v, want refused as unbound", got)
	}
	if out, err := keys(t).CloseKey(t.Context(), channel.AskKey(parts.arrival)); err != nil || out.State != ledger.KeyWasClosed {
		t.Errorf("the ask's key = %+v, %v; want closed by the refusal", out, err)
	}
	if len(parts.answers.said) != 1 {
		t.Errorf("said = %v, want the refusal said once", parts.answers.said)
	}
}

// A worker opened the run and died before settling. The next one finds the person's
// binding gone, and the ask is still that run's: refusing it would contradict the ledger.
func TestSweep_aRefusalForAnAskWhoseRunExists_settlesItOpened(t *testing.T) {
	c, parts := consumerWith(t, "<@U07BOT> triagem algo", func(p *consumerParts) { p.bound = false })
	openedByAnotherWorker(t, parts, "run_held")
	sweepAndAnswer(t, c)
	if got := settledOf(t, parts.arrival.EventID); got.status != "opened" || got.run != "run_held" {
		t.Errorf("settled %+v, want opened by run_held", got)
	}
	if len(parts.answers.said) != 0 {
		t.Errorf("said = %v, want no refusal said for an ask whose run exists", parts.answers.said)
	}
}

// The agent was paused between one worker opening and another judging. The decline is a
// refusal like any other, and the run that holds the key wins.
func TestSweep_aDeclineForAnAskWhoseRunExists_settlesItOpened(t *testing.T) {
	c, parts := consumerWith(t, "<@U07BOT> triagem algo", func(p *consumerParts) {
		p.opener.err = fmt.Errorf("%w: it is paused", channel.ErrWontStart)
	})
	openedByAnotherWorker(t, parts, "run_held")
	sweepAndAnswer(t, c)
	if got := settledOf(t, parts.arrival.EventID); got.status != "opened" || got.run != "run_held" {
		t.Errorf("settled %+v, want opened by run_held", got)
	}
	if len(parts.answers.said) != 0 {
		t.Errorf("said = %v, want the decline dropped", parts.answers.said)
	}
}

// Retention erased the refused ask, and Slack delivered the event again. It was answered
// once: it is settled silently, and nobody is told twice.
func TestSweep_aRedeliveredRefusal_isASilentDuplicate(t *testing.T) {
	c, parts := consumerWith(t, "<@U07BOT> triagem algo", func(p *consumerParts) { p.bound = false })
	if _, err := keys(t).CloseKey(t.Context(), channel.AskKey(parts.arrival)); err != nil {
		t.Fatalf("close the key as the first refusal did: %v", err)
	}
	sweepAndAnswer(t, c)
	if got := settledOf(t, parts.arrival.EventID); got.status != "refused" || got.reason != "duplicate" || !got.answered {
		t.Errorf("settled %+v, want a duplicate already counted as said", got)
	}
	if len(parts.answers.said) != 0 {
		t.Errorf("said = %v, want nothing said a second time", parts.answers.said)
	}
}

// The same redelivery, judged as an opening: the ledger refuses the closed key, and the
// ask is a duplicate rather than a failure retried every sweep.
func TestSweep_aRedeliveredAskTheLedgerRefuses_isASilentDuplicate(t *testing.T) {
	c, parts := consumerWith(t, "<@U07BOT> triagem algo", func(p *consumerParts) {
		p.opener.err = fmt.Errorf("trigger: open run: %w", ledger.ErrKeyClosed)
	})
	if _, err := keys(t).CloseKey(t.Context(), channel.AskKey(parts.arrival)); err != nil {
		t.Fatalf("close the key as the first refusal did: %v", err)
	}
	sweepAndAnswer(t, c)
	if got := settledOf(t, parts.arrival.EventID); got.status != "refused" || got.reason != "duplicate" || !got.answered {
		t.Errorf("settled %+v, want a duplicate already counted as said", got)
	}
	if len(parts.answers.said) != 0 {
		t.Errorf("said = %v, want nothing said a second time", parts.answers.said)
	}
}

func TestSweep_withoutOutcomeKeys_saysWhatIsMissing(t *testing.T) {
	c := channel.NewConsumer(nil, "worker-1", nil)
	_, err := c.Sweep(t.Context(), time.Minute, 10)
	if err == nil || !strings.Contains(err.Error(), "outcome keys") {
		t.Errorf("err = %v, want it to name the outcome keys", err)
	}
}
