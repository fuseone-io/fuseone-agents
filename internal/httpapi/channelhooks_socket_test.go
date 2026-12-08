package httpapi

import (
	"context"
	"testing"
	"time"

	"github.com/fuseone/agents/internal/channel"
	"github.com/fuseone/agents/internal/channel/slack"
	"github.com/fuseone/agents/internal/domain"
	"github.com/fuseone/agents/internal/ledger"
)

/*
A press that arrived over Socket Mode takes the same decision as one that
arrived over HTTP.

The socket session has no signature to check and no secret to look the
connection up by: it was opened with the connection's app-level token, at the
scope the connection was stored in, and the press is judged by that scope. The
binding store here says the connection serves the whole installation; the
press still decides only inside the scope the session hands in — the one the
worker opened it with (NT-019).
*/
func TestDecideClick_aRunOutsideTheSessionsScope_isNotDecided(t *testing.T) {
	t.Parallel()
	store := ledger.NewMemory()
	parkAt(t, store, "run-fin", domain.Scope{Company: "acme", Area: "finance"})
	hooks := socketHooks(store)

	answer := hooks.DecideClick(context.Background(), cxSession, approveStep2("run-fin"))

	if answer != slack.AnswerForbidden {
		t.Fatalf("answer = %q, want the decision refused", answer)
	}
	if decided(t, store, "run-fin") {
		t.Fatal("a press on acme/cx's session decided acme/finance's run")
	}
}

// The anchor: the same person, the same session, a run of its own area.
func TestDecideClick_aRunInsideTheSessionsScope_isDecidedAsTheConsoleWould(t *testing.T) {
	t.Parallel()
	store := ledger.NewMemory()
	parkAt(t, store, "run-cx", domain.Scope{Company: "acme", Area: "cx"})
	hooks := socketHooks(store)

	answer := hooks.DecideClick(context.Background(), cxSession, approveStep2("run-cx"))

	if answer != slack.AnswerApproved {
		t.Fatalf("answer = %q, want the run approved", answer)
	}
	if !decided(t, store, "run-cx") {
		t.Fatal("want the decision sealed in the run's ledger")
	}
}

var cxSession = channel.Via{Name: "cx-slack", Scope: domain.Scope{Company: "acme", Area: "cx"}}

func approveStep2(run string) slack.Interaction {
	return slack.Interaction{
		User: "U024", Conversation: "#ops", RunID: domain.RunID(run), AtSeq: 2, Approved: true,
	}
}

// socketHooks binds U024 to a person who approves in both areas, through a
// binding store that says the connection serves every scope.
func socketHooks(store *ledger.Memory) *ChannelHooks {
	ana := domain.Principal{
		ID: "usr_ana", Kind: domain.PrincipalUser, Display: "Ana",
		Grants: []domain.Grant{
			{Scope: domain.Scope{Company: "acme", Area: "cx"}, Role: domain.RoleApprover},
			{Scope: domain.Scope{Company: "acme", Area: "finance"}, Role: domain.RoleApprover},
		},
	}
	return NewChannelHooks(NewServer(store, "test"),
		&bindingSpy{bound: map[string]domain.UserID{"U024": "usr_ana"}},
		&directorySpy{who: ana}, time.Now, nil)
}

func decided(t *testing.T, store *ledger.Memory, run string) bool {
	t.Helper()
	steps, err := store.Read(t.Context(), domain.RunID(run), domain.FirstSeq)
	if err != nil {
		t.Fatalf("read %s: %v", run, err)
	}
	for _, step := range steps {
		if step.Kind == domain.StepApprovalDecided {
			return true
		}
	}
	return false
}
