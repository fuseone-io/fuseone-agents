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
Under REPEATABLE READ a transaction reads the snapshot its first statement took, and the
first statement of every binding is the lock it waits on. Whatever the lock serialized,
the reads after it are older than the writer it waited for. So the guarantees that an
account is one person, and that a binding has its conversation, cannot rest on those
reads: they are the database's, and these tests run the writers on a pool whose default
isolation is the stricter one, as an installation's database may be configured.
*/

// repeatableRead is a second pool on the same database whose transactions default to
// REPEATABLE READ, with channels over it.
func repeatableRead(t *testing.T, pool *pgxpool.Pool) *admin.Channels {
	t.Helper()
	config := pool.Config().Copy()
	config.ConnConfig.RuntimeParams["default_transaction_isolation"] = "repeatable read"
	strict, err := pgxpool.NewWithConfig(context.Background(), config)
	if err != nil {
		t.Fatalf("open a repeatable read pool: %v", err)
	}
	t.Cleanup(strict.Close)
	return admin.NewChannels(strict, settings.NewStore(strict, nil), onlySlack{})
}

// peopleFor counts the people an account speaks for anywhere on the connection.
func peopleFor(t *testing.T, pool *pgxpool.Pool, account string) int {
	t.Helper()
	var people int
	if err := pool.QueryRow(context.Background(), `
		select count(distinct value->>'principal') from settings
		where kind in ('channel_identity', 'channel_conversation_identity')
		  and value->>'account' = $1`, account).Scan(&people); err != nil {
		t.Fatalf("count the people: %v", err)
	}
	return people
}

// raced queues two writers on the connection's lock, first ahead of second, and counts
// what was stored. In that order the second's snapshot predates the first's commit, which
// is the order that finds a guard reading it.
func raced(t *testing.T, pool *pgxpool.Pool, first, second func() error) (stored int) {
	t.Helper()
	firstErr, secondErr := racedEach(t, pool, first, second)
	for _, err := range []error{firstErr, secondErr} {
		if err == nil {
			stored++
		}
	}
	return stored
}

// racedEach is raced with each writer's answer.
func racedEach(t *testing.T, pool *pgxpool.Pool, first, second func() error) (error, error) {
	t.Helper()
	barrier := hold(t, pool, "channel:acme-slack")
	firstDone, secondDone := make(chan error, 1), make(chan error, 1)
	go func() { firstDone <- first() }()
	barrier.waitFor(t, 1)
	go func() { secondDone <- second() }()
	barrier.waitFor(t, 2)
	barrier.release(t)
	return <-firstDone, <-secondDone
}

func TestBindInConversation_twoPeopleInTwoRoomsUnderRepeatableRead_oneIsStored(t *testing.T) {
	_, _, pool := conversationChannelsOn(t)
	strict := repeatableRead(t, pool)

	stored := raced(t, pool,
		func() error { return bindIn(t, strict, "C-sec", "U-lara", "usr_lara") },
		func() error { return bindIn(t, strict, "C-alerts", "U-lara", "usr_bob") })

	if stored != 1 || peopleFor(t, pool, "U-lara") != 1 {
		t.Fatalf("stored %d, people %d, want one account speaking for one person", stored, peopleFor(t, pool, "U-lara"))
	}
}

func TestBind_onTheConnectionAndInARoomUnderRepeatableRead_oneIsStored(t *testing.T) {
	_, _, pool := conversationChannelsOn(t)
	strict := repeatableRead(t, pool)

	stored := raced(t, pool,
		func() error {
			return strict.BindIdentity(context.Background(), admin.ChannelIdentity{
				Channel: "acme-slack", Account: "U-lara", Principal: "usr_bob",
			}, "usr_admin")
		},
		func() error { return bindIn(t, strict, "C-sec", "U-lara", "usr_lara") })

	if stored != 1 {
		t.Fatalf("stored %d, want one of the two bindings", stored)
	}
}

// The removal that waited for a binding: refused, and the room keeps its binding, or
// done, and the binding goes with it. Never the room gone and its binding left for the
// same id configured again.
func TestBindInConversation_racingTheRoomsRemovalUnderRepeatableRead_leavesNoBinding(t *testing.T) {
	channels, _, pool := conversationChannelsOn(t)
	strict := repeatableRead(t, pool)
	room := admin.ConversationRef{Channel: "acme-slack", ID: "C-sec", Scope: domain.Scope{Company: "acme", Area: "platform"}}

	_, removal := racedEach(t, pool,
		func() error { return bindIn(t, strict, "C-sec", "U-lara", "usr_lara") },
		func() error { return strict.DeleteConversation(context.Background(), room, "usr_admin") })
	if removal != nil {
		if speaksFor(t, channels, "C-sec", "U-lara") != "usr_lara" {
			t.Fatalf("removal refused (%v) and the room's binding gone, want both kept", removal)
		}
		t.Logf("removal refused: %v", removal)
		return
	}
	if err := channels.PutConversation(context.Background(), "acme-slack", admin.Conversation{
		ID: "C-sec", Enabled: true, Mode: "mentions", Wants: []string{"parked"}, Scope: room.Scope,
	}, "usr_admin"); err != nil {
		t.Fatalf("PutConversation: %v", err)
	}

	if _, bound, err := channels.PrincipalFor(context.Background(), "acme-slack", "C-sec", "U-lara"); err != nil || bound {
		t.Fatalf("bound = %v, %v; want nobody in the room configured again", bound, err)
	}
}

// Linking the person everywhere while they are linked in one room would leave the room's
// link behind, speaking for them, after the link everywhere is removed.
func TestBindIdentity_anAccountLinkedInARoomToTheSamePerson_isRefused(t *testing.T) {
	channels, _ := conversationChannels(t)
	if err := bindIn(t, channels, "C-sec", "U-lara", "usr_lara"); err != nil {
		t.Fatalf("bind in C-sec: %v", err)
	}

	err := channels.BindIdentity(context.Background(), admin.ChannelIdentity{
		Channel: "acme-slack", Account: "U-lara", Principal: "usr_lara",
	}, "usr_admin")

	if !errors.Is(err, admin.ErrBoundInAConversation) {
		t.Fatalf("err = %v, want refused while linked in a room", err)
	}
}

// A binary from before conversation bindings writes the connection's binding with no
// check of them. The database refuses it, for the same person and for another.
func TestOldWriter_aBindingOnTheConnectionOverARoomsBinding_isRefusedByTheDatabase(t *testing.T) {
	for _, who := range []string{"usr_lara", "usr_bob"} {
		t.Run(who, func(t *testing.T) {
			channels, store := conversationChannels(t)
			if err := bindIn(t, channels, "C-sec", "U-lara", "usr_lara"); err != nil {
				t.Fatalf("bind in C-sec: %v", err)
			}

			err := store.Put(context.Background(), settings.Setting{
				ScopeKind: settings.ScopeInstallation, Kind: admin.KindChannelIdentity,
				Name: "acme-slack/U-lara", Enabled: true, UpdatedBy: "old",
				Value: []byte(`{"channel":"acme-slack","account":"U-lara","principal":"` + who + `"}`),
			})

			if err == nil {
				t.Fatal("stored, want the database to refuse a second binding of the account")
			}
		})
	}
}

// The trail says who removed the room, for the links that went with it.
func TestDeleteConversation_recordsWhoWithdrewItsBindings(t *testing.T) {
	channels, _, pool := conversationChannelsOn(t)
	if err := bindIn(t, channels, "C-sec", "U-lara", "usr_lara"); err != nil {
		t.Fatalf("bind in C-sec: %v", err)
	}

	if err := channels.DeleteConversation(context.Background(), admin.ConversationRef{
		Channel: "acme-slack", ID: "C-sec", Scope: domain.Scope{Company: "acme", Area: "platform"},
	}, "usr_remover"); err != nil {
		t.Fatalf("DeleteConversation: %v", err)
	}

	var by string
	if err := pool.QueryRow(context.Background(), `
		select principal_id from admin_events
		where action = 'channel.identity.unbound' and target = $1`,
		channel.ConversationKey("acme-slack", "C-sec")+"/U-lara").Scan(&by); err != nil || by != "usr_remover" {
		t.Fatalf("recorded by %q, %v; want the person who removed the room", by, err)
	}
}

// A connection's key counts its name in bytes, as Go does. A name with an accent counted
// in characters by the schema would hold the room's link under another account's name, and
// the older writer would find the account free.
func TestOldWriter_onAConnectionNamedWithAnAccent_isRefusedByTheDatabase(t *testing.T) {
	pool := freshPool(t)
	store := settings.NewStore(pool, nil)
	aConnection(t, store, "produção")
	channels := admin.NewChannels(pool, store, onlySlack{})
	if err := channels.PutConversation(context.Background(), "produção", admin.Conversation{
		ID: "C-sec", Enabled: true, Mode: "mentions", Wants: []string{"parked"},
		Scope: domain.Scope{Company: "acme", Area: "platform"},
	}, "usr_admin"); err != nil {
		t.Fatalf("PutConversation: %v", err)
	}
	if err := channels.BindInConversation(context.Background(), admin.ConversationIdentity{
		Channel: "produção", Conversation: "C-sec", Account: "U1", Principal: "usr_ana",
	}, "usr_admin", nil); err != nil {
		t.Fatalf("bind in C-sec: %v", err)
	}

	err := store.Put(context.Background(), settings.Setting{
		ScopeKind: settings.ScopeInstallation, Kind: admin.KindChannelIdentity,
		Name: "produção/U1", Enabled: true, UpdatedBy: "old",
		Value: []byte(`{"channel":"produção","account":"U1","principal":"usr_bob"}`),
	})

	if err == nil {
		t.Fatal("stored, want the database to refuse a second person for the account")
	}
}
