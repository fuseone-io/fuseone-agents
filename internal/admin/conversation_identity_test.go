package admin_test

import (
	"context"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/fuseone/agents/internal/admin"
	"github.com/fuseone/agents/internal/channel"
	"github.com/fuseone/agents/internal/domain"
	"github.com/fuseone/agents/internal/settings"
)

/*
A binding made inside one conversation.

A binding on the connection lets an account speak for its person in every
conversation of the workspace. One made in a conversation lets it speak there
and nowhere else, so an administrator can give one room to people who must not
reach the others.
*/

func conversationChannels(t *testing.T) (*admin.Channels, *settings.Store) {
	t.Helper()
	channels, store, _ := conversationChannelsOn(t)
	return channels, store
}

func conversationChannelsOn(t *testing.T) (*admin.Channels, *settings.Store, *pgxpool.Pool) {
	t.Helper()
	pool := freshPool(t)
	store := settings.NewStore(pool, nil)
	aConnection(t, store, "acme-slack")
	channels := admin.NewChannels(pool, store, onlySlack{})
	for _, id := range []string{"C-sec", "C-alerts"} {
		if err := channels.PutConversation(context.Background(), "acme-slack", admin.Conversation{
			ID: id, Enabled: true, Mode: "mentions", Wants: []string{"parked"},
			Scope: domain.Scope{Company: "acme", Area: "platform"},
		}, "usr_admin"); err != nil {
			t.Fatalf("PutConversation %s: %v", id, err)
		}
	}
	return channels, store, pool
}

func bindIn(t *testing.T, channels *admin.Channels, conversation, account string, who domain.UserID) error {
	t.Helper()
	return channels.BindInConversation(context.Background(), admin.ConversationIdentity{
		Channel: "acme-slack", Conversation: conversation, Account: account, Principal: who,
	}, "usr_admin", nil)
}

func speaksFor(t *testing.T, channels *admin.Channels, conversation, account string) domain.UserID {
	t.Helper()
	who, bound, err := channels.PrincipalFor(context.Background(), "acme-slack", conversation, account)
	if err != nil {
		t.Fatalf("PrincipalFor %s in %s: %v", account, conversation, err)
	}
	if !bound {
		return ""
	}
	return who
}

func TestPrincipalFor_anAccountBoundInOneConversation_speaksOnlyThere(t *testing.T) {
	channels, _ := conversationChannels(t)
	if err := bindIn(t, channels, "C-sec", "U-lara", "usr_lara"); err != nil {
		t.Fatalf("BindInConversation: %v", err)
	}

	if got := speaksFor(t, channels, "C-sec", "U-lara"); got != "usr_lara" {
		t.Errorf("in C-sec it speaks for %q, want usr_lara", got)
	}
	for _, elsewhere := range []string{"C-alerts", "D-private", ""} {
		if got := speaksFor(t, channels, elsewhere, "U-lara"); got != "" {
			t.Errorf("in %q it speaks for %q, want nobody", elsewhere, got)
		}
	}
}

func TestPrincipalFor_aBindingOnTheConnection_speaksInEveryConversation(t *testing.T) {
	channels, _ := conversationChannels(t)
	if err := channels.BindIdentity(context.Background(), admin.ChannelIdentity{
		Channel: "acme-slack", Account: "U-ana", Principal: "usr_ana",
	}, "usr_admin"); err != nil {
		t.Fatalf("BindIdentity: %v", err)
	}

	for _, where := range []string{"C-sec", "C-alerts", "D-private"} {
		if got := speaksFor(t, channels, where, "U-ana"); got != "usr_ana" {
			t.Errorf("in %s it speaks for %q, want usr_ana", where, got)
		}
	}
}

func TestBindInConversation_samePersonInTwoConversations_speaksInBoth(t *testing.T) {
	channels, _ := conversationChannels(t)
	for _, where := range []string{"C-sec", "C-alerts"} {
		if err := bindIn(t, channels, where, "U-lara", "usr_lara"); err != nil {
			t.Fatalf("BindInConversation %s: %v", where, err)
		}
	}

	for _, where := range []string{"C-sec", "C-alerts"} {
		if got := speaksFor(t, channels, where, "U-lara"); got != "usr_lara" {
			t.Errorf("in %s it speaks for %q, want usr_lara", where, got)
		}
	}
}

// One Slack account is one person. Bound in a conversation to somebody else
// than it already speaks for, the account would be two people at once.
func TestBindInConversation_anAccountThatSpeaksForSomebodyElse_isRefused(t *testing.T) {
	channels, _ := conversationChannels(t)
	if err := bindIn(t, channels, "C-sec", "U-lara", "usr_lara"); err != nil {
		t.Fatalf("BindInConversation: %v", err)
	}

	err := bindIn(t, channels, "C-alerts", "U-lara", "usr_bob")

	if !errors.Is(err, admin.ErrAccountSpeaksForAnother) {
		t.Fatalf("err = %v, want ErrBoundInAConversation", err)
	}
	if got := speaksFor(t, channels, "C-alerts", "U-lara"); got != "" {
		t.Errorf("C-alerts speaks for %q, want nobody", got)
	}
}

// A binding on the connection already reaches this conversation, so a second
// one here could only disagree with it or say nothing.
func TestBindInConversation_anAccountBoundOnTheConnection_isRefused(t *testing.T) {
	channels, _ := conversationChannels(t)
	if err := channels.BindIdentity(context.Background(), admin.ChannelIdentity{
		Channel: "acme-slack", Account: "U-ana", Principal: "usr_ana",
	}, "usr_admin"); err != nil {
		t.Fatalf("BindIdentity: %v", err)
	}

	err := bindIn(t, channels, "C-sec", "U-ana", "usr_ana")

	if !errors.Is(err, admin.ErrBoundOnTheConnection) {
		t.Fatalf("err = %v, want ErrBoundOnTheConnection", err)
	}
}

func TestBindIdentity_anAccountBoundInAConversationToSomebodyElse_isRefused(t *testing.T) {
	channels, _ := conversationChannels(t)
	if err := bindIn(t, channels, "C-sec", "U-lara", "usr_lara"); err != nil {
		t.Fatalf("BindInConversation: %v", err)
	}

	err := channels.BindIdentity(context.Background(), admin.ChannelIdentity{
		Channel: "acme-slack", Account: "U-lara", Principal: "usr_bob",
	}, "usr_admin")

	if !errors.Is(err, admin.ErrBoundInAConversation) {
		t.Fatalf("err = %v, want ErrAccountSpeaksForAnother", err)
	}
	if got := speaksFor(t, channels, "C-alerts", "U-lara"); got != "" {
		t.Errorf("the account speaks for %q everywhere, want nobody", got)
	}
}

func TestBindInConversation_aConversationTheConnectionDoesNotHave_isRefused(t *testing.T) {
	channels, _ := conversationChannels(t)

	err := bindIn(t, channels, "C-nowhere", "U-lara", "usr_lara")

	if !errors.Is(err, admin.ErrNoConversation) {
		t.Fatalf("err = %v, want ErrNoConversation", err)
	}
}

func TestBindInConversation_withoutAccountOrPerson_isRefused(t *testing.T) {
	channels, _ := conversationChannels(t)

	for _, c := range []struct {
		account string
		who     domain.UserID
		want    error
	}{
		{"", "usr_lara", admin.ErrNoAccount},
		{"U-lara", " ", admin.ErrNoPrincipal},
		{"U/lara", "usr_lara", admin.ErrAccountSeparator},
	} {
		if err := bindIn(t, channels, "C-sec", c.account, c.who); !errors.Is(err, c.want) {
			t.Errorf("bind %q to %q: err = %v, want %v", c.account, c.who, err, c.want)
		}
	}
}

func TestUnbindInConversation_removesOnlyThatConversation(t *testing.T) {
	channels, _ := conversationChannels(t)
	for _, where := range []string{"C-sec", "C-alerts"} {
		if err := bindIn(t, channels, where, "U-lara", "usr_lara"); err != nil {
			t.Fatalf("BindInConversation %s: %v", where, err)
		}
	}

	if err := channels.UnbindInConversation(context.Background(),
		"acme-slack", "C-sec", "U-lara", "usr_admin", nil); err != nil {
		t.Fatalf("UnbindInConversation: %v", err)
	}

	if got := speaksFor(t, channels, "C-sec", "U-lara"); got != "" {
		t.Errorf("C-sec still speaks for %q", got)
	}
	if got := speaksFor(t, channels, "C-alerts", "U-lara"); got != "usr_lara" {
		t.Errorf("C-alerts speaks for %q, want usr_lara", got)
	}
}

// Removing a conversation takes its bindings with it, whoever removes it and
// however: a conversation configured again later under the same id must not
// find people bound to it by somebody who meant the old one. The database does
// it, so an older binary removing the row does it too.
func TestConversationRemoved_byPlainSQL_takesItsBindings(t *testing.T) {
	channels, _, pool := conversationChannelsOn(t)
	if err := bindIn(t, channels, "C-sec", "U-lara", "usr_lara"); err != nil {
		t.Fatalf("BindInConversation: %v", err)
	}

	if _, err := pool.Exec(context.Background(),
		`delete from settings where kind = $1 and name = $2`,
		string(channel.KindConversation), channel.ConversationKey("acme-slack", "C-sec")); err != nil {
		t.Fatalf("delete the conversation: %v", err)
	}

	if got := speaksFor(t, channels, "C-sec", "U-lara"); got != "" {
		t.Errorf("the removed conversation still speaks for %q", got)
	}
}

// A binding for a conversation that is not there is refused by the database,
// so no writer, of any version, can leave one waiting for the id to come back.
func TestConversationBinding_withNoConversation_isRefusedByTheDatabase(t *testing.T) {
	channels, store := conversationChannels(t)

	err := store.Put(context.Background(), settings.Setting{
		ScopeKind: settings.ScopeInstallation, Kind: admin.KindConversationIdentity,
		Name:  channel.ConversationKey("acme-slack", "C-nowhere") + "/U-lara",
		Value: []byte(`{"principal":"usr_lara"}`), Enabled: true, UpdatedBy: "test",
	})

	if err == nil {
		t.Fatal("stored a binding for a conversation that does not exist")
	}
	if got := speaksFor(t, channels, "C-nowhere", "U-lara"); got != "" {
		t.Errorf("it speaks for %q", got)
	}
}

func TestRemoveChannel_withConversationBindings_removesThem(t *testing.T) {
	channels, store := conversationChannels(t)
	if err := bindIn(t, channels, "C-sec", "U-lara", "usr_lara"); err != nil {
		t.Fatalf("BindInConversation: %v", err)
	}

	if err := channels.DeleteChannel(context.Background(), "acme-slack", "usr_admin", true); err != nil {
		t.Fatalf("DeleteChannel: %v", err)
	}

	left, err := store.List(context.Background(), admin.KindConversationIdentity)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(left) != 0 {
		t.Errorf("left behind %d conversation bindings", len(left))
	}
}

// A private approval message is sent to whoever may decide anywhere, and a
// press there is not in the conversation the account was bound in. Addressed,
// it would be a message its reader cannot answer.
func TestAccountsOn_leavesOutAccountsBoundInAConversation(t *testing.T) {
	channels, _ := conversationChannels(t)
	if err := bindIn(t, channels, "C-sec", "U-lara", "usr_lara"); err != nil {
		t.Fatalf("BindInConversation: %v", err)
	}

	found, err := channels.AccountsOn(context.Background(), "acme-slack", []domain.UserID{"usr_lara"})
	if err != nil {
		t.Fatalf("AccountsOn: %v", err)
	}
	if len(found) != 0 {
		t.Errorf("addressed %v, want nobody", found)
	}
}

func TestIdentities_listConversationBindingsWithTheirConversation(t *testing.T) {
	channels, _ := conversationChannels(t)
	if err := bindIn(t, channels, "C-sec", "U-lara", "usr_lara"); err != nil {
		t.Fatalf("BindInConversation: %v", err)
	}

	listed, err := channels.Identities(context.Background())
	if err != nil {
		t.Fatalf("Identities: %v", err)
	}
	if len(listed) != 1 || listed[0].Conversation != "C-sec" ||
		listed[0].Account != "U-lara" || listed[0].Principal != "usr_lara" || listed[0].Channel != "acme-slack" {
		t.Fatalf("listed %+v, want U-lara for usr_lara in C-sec", listed)
	}
}

// The connection's revision names what its answer carries, so a client holding
// the answer from before a binding was made cannot write over it unseen.
func TestNamed_aConversationBinding_changesTheRevision(t *testing.T) {
	channels, _ := conversationChannels(t)
	ctx := context.Background()
	before, _, err := channels.Named(ctx, "acme-slack")
	if err != nil {
		t.Fatalf("Named: %v", err)
	}

	if err := bindIn(t, channels, "C-sec", "U-lara", "usr_lara"); err != nil {
		t.Fatalf("BindInConversation: %v", err)
	}

	after, bound, err := channels.Named(ctx, "acme-slack")
	if err != nil {
		t.Fatalf("Named: %v", err)
	}
	if after.Revision == before.Revision {
		t.Error("the revision held still while a binding arrived")
	}
	if len(bound) != 1 || bound[0].Conversation != "C-sec" {
		t.Errorf("bound = %+v, want the conversation binding", bound)
	}
}

/*
One account, two people, at once.

A binding on the connection and one in a conversation, for the same account and
two different people, arriving together. Each reads whether the other exists
before writing, so unless both judge under the same lock, both find nothing
and the account ends up speaking for two people.
*/
func TestBind_onTheConnectionAndInAConversationAtOnce_onlyOneIsStored(t *testing.T) {
	channels, _, pool := conversationChannelsOn(t)
	barrier := hold(t, pool, "channel:acme-slack")

	results := make(chan error, 2)
	go func() {
		results <- channels.BindIdentity(context.Background(), admin.ChannelIdentity{
			Channel: "acme-slack", Account: "U-lara", Principal: "usr_bob",
		}, "usr_admin")
	}()
	go func() { results <- bindIn(t, channels, "C-sec", "U-lara", "usr_lara") }()
	barrier.waitFor(t, 2)
	barrier.release(t)

	stored, refused := 0, 0
	for range 2 {
		switch err := <-results; {
		case err == nil:
			stored++
		case errors.Is(err, admin.ErrAccountSpeaksForAnother), errors.Is(err, admin.ErrBoundOnTheConnection),
			errors.Is(err, admin.ErrBoundInAConversation):
			refused++
		default:
			t.Fatalf("bind: %v", err)
		}
	}
	if stored != 1 || refused != 1 {
		t.Fatalf("stored %d, refused %d, want one of each", stored, refused)
	}
}
