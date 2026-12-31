package admin_test

import (
	"context"
	"testing"
	"time"

	"github.com/fuseone/agents/internal/admin"
	"github.com/fuseone/agents/internal/domain"
	"github.com/fuseone/agents/internal/settings"
)

/*
Who an account speaks for, and the three answers.

Nobody is the ordinary one: most people in a workspace have never been bound,
and a message from one of them is somebody the platform does not know rather
than something going wrong. What must never happen is guessing — an unbound
account acts as no one at all.
*/

func TestPrincipalFor_anAccountNobodyBound_isNobodyAndNotAnError(t *testing.T) {
	channels, _ := boundChannels(t)

	who, bound, err := channels.PrincipalFor(context.Background(), "acme-slack", "C-any", "U-stranger")
	if err != nil {
		t.Fatalf("PrincipalFor: %v", err)
	}
	if bound || who != "" {
		t.Errorf("got %q (%v), want nobody", who, bound)
	}
}

func TestSeenAccounts_areHintsUpdatedByChannelAndAccount(t *testing.T) {
	channels, _ := boundChannels(t)
	ctx := context.Background()
	first := time.Date(2026, 8, 19, 10, 0, 0, 0, time.UTC)
	later := first.Add(2 * time.Hour)

	if err := channels.MarkAccountSeen(ctx, "acme-slack", "U024", "C-old", first); err != nil {
		t.Fatalf("MarkAccountSeen: %v", err)
	}
	if err := channels.MarkAccountSeen(ctx, "acme-slack", "U024", "C-alerts", later); err != nil {
		t.Fatalf("MarkAccountSeen again: %v", err)
	}
	if err := channels.MarkAccountSeen(ctx, "acme-slack", "U024", "C-old-retry", first); err != nil {
		t.Fatalf("MarkAccountSeen old retry: %v", err)
	}

	seen, err := channels.SeenAccounts(ctx)
	if err != nil {
		t.Fatalf("SeenAccounts: %v", err)
	}
	if len(seen) != 1 {
		t.Fatalf("seen = %+v, want one row updated in place", seen)
	}
	if seen[0].Conversation != "C-alerts" || !seen[0].LastSeen.Equal(later) {
		t.Fatalf("seen = %+v, want the last observation", seen[0])
	}
}

func TestPrincipalFor_aBoundAccount_answersWho(t *testing.T) {
	channels, _ := boundChannels(t)
	ctx := context.Background()

	if err := channels.BindIdentity(ctx, admin.ChannelIdentity{
		Channel: "acme-slack", Account: "U024", Principal: "usr_ana",
	}, "usr_admin"); err != nil {
		t.Fatalf("BindIdentity: %v", err)
	}

	who, bound, err := channels.PrincipalFor(ctx, "acme-slack", "C-any", "U024")
	if err != nil || !bound || who != "usr_ana" {
		t.Errorf("got %q (%v, %v), want usr_ana", who, bound, err)
	}
}

/*
A row that exists, is enabled and cannot be read is corrupted configuration.

Answered as "nobody", somebody goes and links an account that already has a
row — and the row that is wrong stays wrong, because nothing ever said it was
there. Writing one is refused, so it arrives another way: a restore, a
migration, a hand-edited database. Which is exactly why the read has to defend
itself rather than trust the write.
*/
func TestPrincipalFor_aStoredBindingNobodyCanRead_isAnError(t *testing.T) {
	channels, store := boundChannels(t)
	ctx := context.Background()

	if err := store.Put(ctx, settings.Setting{
		ScopeKind: settings.ScopeInstallation,
		Kind:      admin.KindChannelIdentity,
		Name:      "acme-slack/U404",
		Value:     []byte(`{"channel":"acme-slack","account":"U404"}`),
		Enabled:   true, UpdatedBy: "restore",
	}); err != nil {
		t.Fatalf("write the broken row: %v", err)
	}

	if _, bound, err := channels.PrincipalFor(ctx, "acme-slack", "C-any", "U404"); err == nil {
		t.Errorf("bound = %v with no error, want the corrupt row reported", bound)
	}
}

func boundChannels(t *testing.T) (*admin.Channels, *settings.Store) {
	t.Helper()
	pool := freshPool(t)
	store := settings.NewStore(pool, nil)
	aConnection(t, store, "acme-slack")
	return admin.NewChannels(pool, store, onlySlack{}), store
}

/*
A binding the runtime denounces is a binding the screen shows.

The listing used to skip a row it could not read, so an operator met an error
naming a binding the console said did not exist — the platform disagreeing with
itself about the very row they had been sent to fix. What names it is recovered
from the key, which is outside the value that failed to parse, so it can still
be removed.
*/
func TestIdentities_aStoredBindingNobodyCanRead_isListedAsBroken(t *testing.T) {
	channels, store := boundChannels(t)
	ctx := context.Background()

	if err := store.Put(ctx, settings.Setting{
		ScopeKind: settings.ScopeInstallation,
		Kind:      admin.KindChannelIdentity,
		Name:      "acme-slack/U404",
		// Valid JSON with no principal. The column is JSONB, so a value that
		// is not JSON never reaches it — the corruption that can occur is a
		// row that parses and says nothing.
		Value:   []byte(`{"channel":"acme-slack","account":"U404"}`),
		Enabled: true, UpdatedBy: "restore",
	}); err != nil {
		t.Fatalf("write the broken row: %v", err)
	}

	listed, err := channels.Identities(ctx)
	if err != nil {
		t.Fatalf("Identities: %v", err)
	}

	var found *admin.ChannelIdentity
	for i, one := range listed {
		if one.Account == "U404" {
			found = &listed[i]
		}
	}
	if found == nil {
		t.Fatalf("listed = %+v, want the broken row shown", listed)
	}
	if !found.Unreadable {
		t.Error("the broken row is listed as though it were fine")
	}
	// Recovered from the key, so the row can be pointed at and removed.
	if found.Channel != "acme-slack" {
		t.Errorf("channel = %q, want it recovered from the key", found.Channel)
	}
}

/*
A row that kept half of itself is still removable.

Recovered as a pair, a value that held its channel and lost its account had the
recovered account thrown away with it — and the account is the half the console
removes a row by, so the row became unremovable by exactly the screen sent to
remove it.
*/
func TestIdentities_aBrokenRowMissingItsAccount_recoversItFromTheKey(t *testing.T) {
	channels, store := boundChannels(t)
	ctx := context.Background()

	if err := store.Put(ctx, settings.Setting{
		ScopeKind: settings.ScopeInstallation,
		Kind:      admin.KindChannelIdentity,
		Name:      "acme-slack/U505",
		// It kept the channel and lost everything else.
		Value:   []byte(`{"channel":"acme-slack"}`),
		Enabled: true, UpdatedBy: "restore",
	}); err != nil {
		t.Fatalf("write the half-broken row: %v", err)
	}

	listed, err := channels.Identities(ctx)
	if err != nil {
		t.Fatalf("Identities: %v", err)
	}

	for _, one := range listed {
		if one.Channel == "acme-slack" && one.Account == "U505" {
			if !one.Unreadable {
				t.Error("the row is listed as though it were fine")
			}
			return
		}
	}
	t.Errorf("listed = %+v, want the row nameable enough to remove", listed)
}

/*
A corrupted value does not get to say where its row lives.

Preferring the value where it said something was still trusting the part that
is broken: a row keyed under one channel whose contents claim another would be
listed on the wrong card, and then deleted by a request naming a channel it was
never under — so the row survives every attempt to remove it, from the one
screen that offers to.
*/
func TestIdentities_aBrokenRowClaimingAnotherChannel_isNamedByItsKey(t *testing.T) {
	channels, store := boundChannels(t)
	ctx := context.Background()

	if err := store.Put(ctx, settings.Setting{
		ScopeKind: settings.ScopeInstallation,
		Kind:      admin.KindChannelIdentity,
		Name:      "acme-slack/U505",
		Value:     []byte(`{"channel":"old-slack","display":"Ana"}`),
		Enabled:   true, UpdatedBy: "restore",
	}); err != nil {
		t.Fatalf("write the lying row: %v", err)
	}

	listed, err := channels.Identities(ctx)
	if err != nil {
		t.Fatalf("Identities: %v", err)
	}

	for _, one := range listed {
		if one.Account != "U505" {
			continue
		}
		if one.Channel != "acme-slack" {
			t.Errorf("channel = %q, want the one the key says", one.Channel)
		}
		// The hint survives, because it names nothing and helps somebody
		// decide whether to remove the row.
		if one.Display != "Ana" {
			t.Errorf("display = %q, want the hint kept", one.Display)
		}
		return
	}
	t.Errorf("listed = %+v, want the row under the channel it is stored beneath", listed)
}

/*
A working binding is shown under the key that makes it work.

`PrincipalFor` grants by the key, so a row keyed `acme-slack/U505` whose value
claims `old-slack/U777` gives authority to the first and was shown and removed
as the second — the console offering to remove a binding that is not the one
doing anything, while the one that is stays.

The copies inside the value are written from the same inputs as the key, so
they diverge only by restore or by hand. Which is exactly the moment the screen
has to agree with the runtime.
*/
func TestIdentities_aWorkingBindingWhoseValueDisagrees_isNamedByItsKey(t *testing.T) {
	channels, store := boundChannels(t)
	ctx := context.Background()

	if err := store.Put(ctx, settings.Setting{
		ScopeKind: settings.ScopeInstallation,
		Kind:      admin.KindChannelIdentity,
		Name:      "acme-slack/U505",
		Value: []byte(
			`{"channel":"old-slack","account":"U777","principal":"usr_disagree"}`),
		Enabled: true, UpdatedBy: "restore",
	}); err != nil {
		t.Fatalf("write the disagreeing row: %v", err)
	}

	listed, err := channels.Identities(ctx)
	if err != nil {
		t.Fatalf("Identities: %v", err)
	}

	var found *admin.ChannelIdentity
	for i, one := range listed {
		if one.Principal == "usr_disagree" {
			found = &listed[i]
		}
	}
	if found == nil {
		t.Fatalf("listed = %+v, want the binding", listed)
	}
	if found.Channel != "acme-slack" || found.Account != "U505" {
		t.Errorf("shown as %s/%s, want the key that grants the authority",
			found.Channel, found.Account)
	}

	// And it is the same pair the runtime answers to.
	who, bound, err := channels.PrincipalFor(ctx, found.Channel, "C-any", found.Account)
	if err != nil || !bound || who != "usr_disagree" {
		t.Errorf("the shown binding is not the one that works: %q (%v, %v)", who, bound, err)
	}
}

/*
A binding stored where nothing reads it is listed, marked, and removable.

Bindings live at the installation, which is the only position PrincipalFor reads
and the only one AccountsOn will address from. A row at a company or an area —
restore, migration, a hand-edited settings row — therefore grants nobody
anything, and the console showed it as an ordinary binding and offered a delete
that removed nothing: keyed at the installation, the removal matched no row,
reported success, and left it on the screen to be tried again.
*/
func TestIdentities_aBindingStoredOutsideTheInstallation_isMarkedAndRemovable(t *testing.T) {
	channels, store := boundChannels(t)
	ctx := context.Background()

	// The row the administration will not write.
	if err := store.Put(ctx, settings.Setting{
		ScopeKind: settings.ScopeArea,
		Scope:     domain.Scope{Company: "acme", Area: "ops"},
		Kind:      admin.KindChannelIdentity, Name: "acme-slack/U-MISPLACED",
		Value: []byte(`{"channel":"acme-slack","account":"U-MISPLACED",` +
			`"principal":"usr_ana","display":"Ana"}`),
		Enabled: true, UpdatedBy: "restore",
	}); err != nil {
		t.Fatalf("write the misplaced row: %v", err)
	}

	listed, err := channels.Identities(ctx)
	if err != nil {
		t.Fatalf("Identities: %v", err)
	}
	found := identityNamed(listed, "U-MISPLACED")
	if found == nil {
		t.Fatal("the misplaced binding is not listed, so nobody can repair it")
	}
	if !found.Misplaced {
		t.Error("it is listed as an ordinary binding, claiming an authority it has not got")
	}

	if err := channels.UnbindIdentity(ctx, "acme-slack", "U-MISPLACED", "usr_ana"); err != nil {
		t.Fatalf("UnbindIdentity: %v", err)
	}
	after, err := channels.Identities(ctx)
	if err != nil {
		t.Fatalf("Identities after the removal: %v", err)
	}
	if identityNamed(after, "U-MISPLACED") != nil {
		t.Error("the delete reported success and the binding is still there")
	}
}

// And a binding where it belongs is not marked, and is still removed by the
// same call — the position is found, not assumed in either direction.
func TestIdentities_aBindingAtTheInstallation_isOrdinaryAndRemovable(t *testing.T) {
	channels, _ := boundChannels(t)
	ctx := context.Background()

	if err := channels.BindIdentity(ctx, admin.ChannelIdentity{
		Channel: "acme-slack", Account: "U-BOUND", Principal: "usr_ana",
	}, "usr_ana"); err != nil {
		t.Fatalf("BindIdentity: %v", err)
	}

	listed, err := channels.Identities(ctx)
	if err != nil {
		t.Fatalf("Identities: %v", err)
	}
	if found := identityNamed(listed, "U-BOUND"); found == nil || found.Misplaced {
		t.Fatalf("binding = %+v, want an ordinary one", found)
	}

	if err := channels.UnbindIdentity(ctx, "acme-slack", "U-BOUND", "usr_ana"); err != nil {
		t.Fatalf("UnbindIdentity: %v", err)
	}
	after, err := channels.Identities(ctx)
	if err != nil {
		t.Fatalf("Identities after the removal: %v", err)
	}
	if identityNamed(after, "U-BOUND") != nil {
		t.Error("the ordinary binding survived its own removal")
	}
}

func identityNamed(listed []admin.ChannelIdentity, account string) *admin.ChannelIdentity {
	for i, one := range listed {
		if one.Account == account {
			return &listed[i]
		}
	}
	return nil
}

/*
Revoking a binding revokes it, whatever else is stored under the same key.

A misplaced copy and the live binding can exist at once, and on the screen they
are one thing: one account, one button. Removing "the misplaced one" answered a
request to take somebody's authority away by deleting the inert copy — reporting
success, leaving the live row, and `PrincipalFor` going on naming them.

The worst shape a delete can have: it is the act somebody takes when they have
decided that person must stop being able to decide.
*/
func TestUnbindIdentity_withAMisplacedCopy_leavesNobodyBound(t *testing.T) {
	channels, store := boundChannels(t)
	ctx := context.Background()

	if err := channels.BindIdentity(ctx, admin.ChannelIdentity{
		Channel: "acme-slack", Account: "U-BOTH", Principal: "usr_active",
	}, "usr_ana"); err != nil {
		t.Fatalf("BindIdentity: %v", err)
	}
	// The copy a restore left behind, under the same key.
	if err := store.Put(ctx, settings.Setting{
		ScopeKind: settings.ScopeArea,
		Scope:     domain.Scope{Company: "acme", Area: "ops"},
		Kind:      admin.KindChannelIdentity, Name: "acme-slack/U-BOTH",
		Value: []byte(`{"channel":"acme-slack","account":"U-BOTH",` +
			`"principal":"usr_active"}`),
		Enabled: true, UpdatedBy: "restore",
	}); err != nil {
		t.Fatalf("write the misplaced copy: %v", err)
	}

	if err := channels.UnbindIdentity(ctx, "acme-slack", "U-BOTH", "usr_ana"); err != nil {
		t.Fatalf("UnbindIdentity: %v", err)
	}

	// The question the operator was answering.
	who, bound, err := channels.PrincipalFor(ctx, "acme-slack", "C-any", "U-BOTH")
	if err != nil {
		t.Fatalf("PrincipalFor: %v", err)
	}
	if bound {
		t.Fatalf("the account still speaks for %s after being unbound", who)
	}
	listed, err := channels.Identities(ctx)
	if err != nil {
		t.Fatalf("Identities: %v", err)
	}
	if identityNamed(listed, "U-BOTH") != nil {
		t.Error("a row survived the withdrawal and is still on the screen")
	}
}
