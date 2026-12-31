package admin_test

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/fuseone/agents/internal/admin"
	"github.com/fuseone/agents/internal/channel"
	"github.com/fuseone/agents/internal/domain"
	"github.com/fuseone/agents/internal/settings"
)

/*
Saving who may ask in a conversation (NT-026).

The list is opened only by somebody at the conversation's door, and only on purpose: a save
that does not carry the field keeps what is stored, and the list becomes empty only when it
is saved empty. A person added must be eligible; an entry already stored is kept as it is,
so an unrelated edit never fails because somebody lost a grant.
*/

var askersRoom = domain.Scope{Company: "acme", Area: "ops"}

// eligibleOnly is a checker that admits the people it names and nobody else, and counts
// whom it was asked about.
type eligibleOnly struct {
	admits []domain.UserID
	asked  [][]domain.UserID
}

func (e *eligibleOnly) Ineligible(_ context.Context, _ pgx.Tx, _ admin.Conversation, people []domain.UserID) ([]domain.UserID, error) {
	e.asked = append(e.asked, slices.Clone(people))
	var out []domain.UserID
	for _, one := range people {
		if !slices.Contains(e.admits, one) {
			out = append(out, one)
		}
	}
	return out, nil
}

func askersChannels(t *testing.T, check admin.AskerCheck) (*admin.Channels, *channel.Configured) {
	t.Helper()
	pool := freshPool(t)
	store := settings.NewStore(pool, testVault(t))
	slackConnection(t, store, "acme-slack")
	channels := admin.NewChannels(pool, store, onlySlack{})
	if check != nil {
		channels = channels.WithAskers(check)
	}
	return channels, channel.NewConfigured(store)
}

func saveAskers(t *testing.T, channels *admin.Channels, askers *[]domain.UserID) error {
	t.Helper()
	return channels.PutConversation(context.Background(), "acme-slack", admin.Conversation{
		ID: "C-ASK", Label: "#ops", Scope: askersRoom, Enabled: true, Askers: askers,
	}, "usr_admin")
}

func storedAskers(t *testing.T, configured *channel.Configured) []domain.UserID {
	t.Helper()
	got, err := configured.Resolve(context.Background(),
		channel.Via{Name: "acme-slack", Scope: domain.Scope{Company: domain.Installation}}, "C-ASK")
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	return got.Askers
}

func TestPutConversation_askers_reachTheWorkersRead(t *testing.T) {
	channels, configured := askersChannels(t, &eligibleOnly{admits: []domain.UserID{"usr_ana", "usr_bia"}})
	if err := saveAskers(t, channels, &[]domain.UserID{"usr_ana", "usr_bia"}); err != nil {
		t.Fatalf("save: %v", err)
	}
	if got := storedAskers(t, configured); !slices.Equal(got, []domain.UserID{"usr_ana", "usr_bia"}) {
		t.Errorf("stored %v, want both", got)
	}
}

func TestPutConversation_withoutTheAskersField_keepsTheStoredList(t *testing.T) {
	channels, configured := askersChannels(t, &eligibleOnly{admits: []domain.UserID{"usr_ana"}})
	if err := saveAskers(t, channels, &[]domain.UserID{"usr_ana"}); err != nil {
		t.Fatalf("save: %v", err)
	}
	if err := saveAskers(t, channels, nil); err != nil {
		t.Fatalf("save without the field: %v", err)
	}
	if got := storedAskers(t, configured); !slices.Equal(got, []domain.UserID{"usr_ana"}) {
		t.Errorf("stored %v after an edit that did not carry the list, want it kept", got)
	}
}

func TestPutConversation_anEmptyAskersList_clearsIt(t *testing.T) {
	channels, configured := askersChannels(t, &eligibleOnly{admits: []domain.UserID{"usr_ana"}})
	if err := saveAskers(t, channels, &[]domain.UserID{"usr_ana"}); err != nil {
		t.Fatalf("save: %v", err)
	}
	if err := saveAskers(t, channels, &[]domain.UserID{}); err != nil {
		t.Fatalf("save empty: %v", err)
	}
	if got := storedAskers(t, configured); len(got) != 0 {
		t.Errorf("stored %v after saving it empty, want nothing", got)
	}
}

func TestPutConversation_addingSomebodyIneligible_isRefusedAndChangesNothing(t *testing.T) {
	channels, configured := askersChannels(t, &eligibleOnly{admits: []domain.UserID{"usr_ana"}})
	if err := saveAskers(t, channels, &[]domain.UserID{"usr_ana"}); err != nil {
		t.Fatalf("save: %v", err)
	}
	err := saveAskers(t, channels, &[]domain.UserID{"usr_ana", "usr_eve"})
	if !errors.Is(err, admin.ErrIneligibleAsker) || !admin.Invalid(err) {
		t.Fatalf("save = %v, want ErrIneligibleAsker as a bad request", err)
	}
	if got := storedAskers(t, configured); !slices.Equal(got, []domain.UserID{"usr_ana"}) {
		t.Errorf("stored %v after a refused save, want the list before it", got)
	}
}

// Only the entries added are judged. One stored and no longer eligible stays, so an
// unrelated edit is not refused because somebody lost a grant this morning.
func TestPutConversation_aStoredEntryThatLostEligibility_isKeptAndNotJudged(t *testing.T) {
	check := &eligibleOnly{admits: []domain.UserID{"usr_ana", "usr_bia"}}
	channels, configured := askersChannels(t, check)
	if err := saveAskers(t, channels, &[]domain.UserID{"usr_ana"}); err != nil {
		t.Fatalf("save: %v", err)
	}
	check.admits = []domain.UserID{"usr_bia"} // usr_ana lost the grant
	check.asked = nil
	if err := saveAskers(t, channels, &[]domain.UserID{"usr_ana", "usr_bia"}); err != nil {
		t.Fatalf("save adding usr_bia: %v", err)
	}
	if !slices.EqualFunc(check.asked, [][]domain.UserID{{"usr_bia"}}, slices.Equal) {
		t.Errorf("judged %v, want only the entry added", check.asked)
	}
	if got := storedAskers(t, configured); !slices.Equal(got, []domain.UserID{"usr_ana", "usr_bia"}) {
		t.Errorf("stored %v, want both", got)
	}
}

// A binary wired without a checker cannot tell who is eligible. Adding anybody is refused
// rather than trusted; keeping or clearing a list judges nobody and still works.
func TestPutConversation_addingAskersWithoutAChecker_isRefused(t *testing.T) {
	channels, _ := askersChannels(t, nil)
	if err := saveAskers(t, channels, &[]domain.UserID{"usr_ana"}); !errors.Is(err, admin.ErrAskersUnchecked) {
		t.Fatalf("save = %v, want ErrAskersUnchecked", err)
	}
	if err := saveAskers(t, channels, &[]domain.UserID{}); err != nil {
		t.Errorf("save empty without a checker: %v", err)
	}
}

// Typed by hand or by a client: blanks go, duplicates go, the order stays.
func TestPutConversation_askers_areStoredOnceEachInTheOrderGiven(t *testing.T) {
	channels, configured := askersChannels(t, &eligibleOnly{admits: []domain.UserID{"usr_ana", "usr_bia"}})
	if err := saveAskers(t, channels, &[]domain.UserID{" usr_bia", "", "usr_ana", "usr_bia "}); err != nil {
		t.Fatalf("save: %v", err)
	}
	if got := storedAskers(t, configured); !slices.Equal(got, []domain.UserID{"usr_bia", "usr_ana"}) {
		t.Errorf("stored %v, want each once in the order given", got)
	}
}

// Only a list saved empty is empty. One that held entries, every one of them blank, is a
// mistake and not a decision to reopen the conversation: refused, and the stored list kept,
// whether or not a checker is wired.
func TestPutConversation_aListOfOnlyBlanks_isRefusedAndKeepsTheStoredOne(t *testing.T) {
	for name, check := range map[string]admin.AskerCheck{
		"with a checker":    &eligibleOnly{admits: []domain.UserID{"usr_bia"}},
		"without a checker": nil,
	} {
		t.Run(name, func(t *testing.T) {
			channels, configured := askersChannels(t, &eligibleOnly{admits: []domain.UserID{"usr_bia"}})
			if err := saveAskers(t, channels, &[]domain.UserID{"usr_bia"}); err != nil {
				t.Fatalf("save: %v", err)
			}
			channels.WithAskers(check)
			err := saveAskers(t, channels, &[]domain.UserID{"", "  ", "\t"})
			if !errors.Is(err, admin.ErrBlankAskers) || !admin.Invalid(err) {
				t.Fatalf("save = %v, want ErrBlankAskers as a bad request", err)
			}
			if got := storedAskers(t, configured); !slices.Equal(got, []domain.UserID{"usr_bia"}) {
				t.Errorf("stored %v, want the list before it", got)
			}
		})
	}
}
