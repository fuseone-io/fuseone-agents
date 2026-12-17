/*
Package connect builds the bot that speaks for a configured channel.

It sits below `channel` rather than inside it because a vendor package imports
the channel types, so the channel package cannot import a vendor package back.
That is the import cycle telling the truth about the layering: the types are
the contract, the vendors implement it, and choosing between them is a third
job that knows both.
*/
package connect

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"

	"github.com/fuseone/agents/internal/channel"
	"github.com/fuseone/agents/internal/channel/slack"
	"github.com/fuseone/agents/internal/domain"
	"github.com/fuseone/agents/internal/settings"
)

/*
Driver is what a vendor has to be able to do to be a channel here.

Posting and saying, both required. Listing conversations is not, because a
vendor that cannot list them is a real difference the console renders as "type
the identifier" — but a vendor that cannot say a sentence back is not a channel
at all, and a table that let one in would compile and then leave every refusal
undeliverable on that connection.
*/
type Driver interface {
	channel.Poster
	Say(ctx context.Context, conversation, thread, text string) error
	SayOutcome(ctx context.Context, at channel.Conversation, text string) error
	Thread(ctx context.Context, conversation, thread, before string) (channel.ThreadContext, error)
	Attachments(ctx context.Context, payload []byte) (channel.Attachments, error)
	OpenReview(ctx context.Context, opening channel.ReviewOpening) (string, error)
}

// Drivers resolves a configured connection to something that can post.
type Drivers struct {
	store *settings.Store
	build map[string]func(channel.Connection, channel.Credentials) Driver
}

func New(store *settings.Store) *Drivers { return newWith(store, drivers) }

// newWith is the same thing over another table, so a test can see which
// credential a name resolved to without a fake vendor over HTTP.
func newWith(
	store *settings.Store, table map[string]func(channel.Connection, channel.Credentials) Driver,
) *Drivers {
	return &Drivers{store: store, build: table}
}

// For reads the connection's credential and builds its driver.
//
// Read on every message rather than cached at start-up, so a rotated token
// takes effect on the next notification instead of at the next deploy — which
// matters most in the case where it was rotated because it leaked.
func (d *Drivers) For(ctx context.Context, name string) (channel.Poster, error) {
	return d.driver(ctx, name)
}

/*
Reply says a sentence in the thread an ask was made in.

This is what satisfies the consumer's Answers: it holds asks from every
connection at once and names the one each refusal belongs to, and resolving
that name is this package's whole job.

Every failure here is an error rather than a shrug, because the caller reads it
as "still owed". A channel switched off, a credential rotated away, a vendor
that was down: all three reverse, and a person hearing their refusal late is a
better outcome than the platform recording that it told them.
*/
func (d *Drivers) Reply(ctx context.Context, name, conversation, thread, text string) error {
	driver, err := d.driver(ctx, name)
	if err != nil {
		return err
	}
	return driver.Say(ctx, conversation, thread, text)
}

// ReplyOutcome says the final answer of a run, rendered in the vendor's own
// safe subset of formatting, calling only whom the conversation allows.
func (d *Drivers) ReplyOutcome(ctx context.Context, name, conversation, thread, text string) error {
	driver, err := d.driver(ctx, name)
	if err != nil {
		return err
	}
	allowed, err := channel.NewConfigured(d.store).AllowedMentionsIn(ctx, name, conversation)
	if err != nil {
		return err
	}
	return driver.SayOutcome(ctx, channel.Conversation{
		Channel: name, ID: conversation, Thread: thread, AllowedMentions: allowed,
	}, text)
}

func (d *Drivers) OpenReview(
	ctx context.Context, name string, opening channel.ReviewOpening,
) (string, error) {
	driver, err := d.driver(ctx, name)
	if err != nil {
		return "", err
	}
	return driver.OpenReview(ctx, opening)
}

// Thread reads bounded context from the connection that received the ask.
func (d *Drivers) Thread(
	ctx context.Context, name, conversation, thread, before string,
) (channel.ThreadContext, error) {
	driver, err := d.driver(ctx, name)
	if err != nil {
		return channel.ThreadContext{}, err
	}
	return driver.Thread(ctx, conversation, thread, before)
}

// Attachments reads the files of an ask with the connection that received it.
func (d *Drivers) Attachments(
	ctx context.Context, name string, payload []byte,
) (channel.Attachments, error) {
	driver, err := d.driver(ctx, name)
	if err != nil {
		return channel.Attachments{}, err
	}
	return driver.Attachments(ctx, payload)
}

func (d *Drivers) driver(ctx context.Context, name string) (Driver, error) {
	return d.driverIf(ctx, name, nil)
}

func (d *Drivers) driverIf(
	ctx context.Context, name string, allow func(settings.ScopeKind, domain.Scope) error,
) (Driver, error) {
	// By name, wherever the connection is stored: the name is unique across
	// scopes, and the row is opened under its own (NT-019). One of no known
	// scope is not opened at all, and a caller allow refuses is not either.
	s, err := d.store.RevealNamedIf(ctx, channel.KindChannel, name, func(kind settings.ScopeKind, at domain.Scope) error {
		if err := channel.RefuseUnknownConnectionScope(kind, at); err != nil {
			return err
		}
		if allow != nil {
			return allow(kind, at)
		}
		return nil
	})
	if err != nil {
		return nil, channel.WrapError(
			channel.CodeConfigurationReadFailed,
			fmt.Errorf("connect: read connection: %w", err),
		)
	}
	if !s.Enabled {
		return nil, channel.NewError(
			channel.CodeConnectionDisabled,
			fmt.Sprintf("connect: channel %q is switched off", name),
		)
	}
	var conn channel.Connection
	if err := json.Unmarshal(s.Value, &conn); err != nil {
		return nil, channel.WrapError(
			channel.CodeInvalidConfiguration,
			fmt.Errorf("connect: read connection %q: %w", name, err),
		)
	}

	creds := channel.ReadCredentials(s.Secret)
	if creds.Token == "" {
		return nil, channel.NewError(
			channel.CodeMissingCredential,
			fmt.Sprintf("connect: channel %q has no credential", name),
		)
	}

	build, known := d.build[conn.Kind]
	if !known {
		// Named rather than ignored. A connection of a kind nobody has built
		// should say so, not fail as a notification that never arrives.
		return nil, channel.NewError(
			channel.CodeUnsupportedKind,
			fmt.Sprintf("connect: channel %q is of an unsupported kind %q", name, conn.Kind),
		)
	}
	return build(conn, creds), nil
}

/*
drivers is every vendor this binary can talk to.

A table rather than a switch, because the console asks what it may offer and
the answer has to be the same list that builds the connection. Two places
saying which vendors exist is one place offering a kind the binary cannot make.
*/
var drivers = map[string]func(conn channel.Connection, creds channel.Credentials) Driver{
	"slack": func(conn channel.Connection, creds channel.Credentials) Driver {
		driver := slack.New(creds.Token)
		if channel.ReceivesPresses(conn, creds) {
			driver = driver.Decidable()
		}
		return driver
	},
}

// Kinds is what this installation can connect, sorted so the console offers
// them in a stable order.
func (d *Drivers) Kinds() []string { return Kinds() }

// Kinds is the same list, without needing a configured store to ask.
func Kinds() []string {
	out := make([]string, 0, len(drivers))
	for kind := range drivers {
		out = append(out, kind)
	}
	slices.Sort(out)
	return out
}

/*
Conversations answers what a connection can be pointed at.

Only the driver knows how, and not every driver can: a channel with no listing
API answers with a refusal the console shows as "type the identifier" rather
than pretending the bot is in nothing.
*/
func (d *Drivers) Conversations(
	ctx context.Context, name string,
) ([]channel.Available, error) {
	driver, err := d.driver(ctx, name)
	if err != nil {
		return nil, err
	}
	return listed(driver, name, ctx)
}

// listed asks a driver what it can be pointed at, if it can say.
func listed(driver Driver, name string, ctx context.Context) ([]channel.Available, error) {
	lister, ok := driver.(interface {
		Conversations(context.Context) ([]slack.Conversation, error)
	})
	if !ok {
		return nil, fmt.Errorf("connect: channel %q cannot list its conversations", name)
	}

	found, err := lister.Conversations(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]channel.Available, 0, len(found))
	for _, c := range found {
		out = append(out, channel.Available{ID: c.ID, Name: c.Name, Private: c.Private})
	}
	return out, nil
}

/*
ForIf is For that asks allow first, on the very row whose credential it opens
(NT-019, phase 4 writers). One read finds the connection, judges where it is
stored and opens its token, so the driver returned is the connection that was
judged: one replaced since an earlier read is judged as itself.
*/
func (d *Drivers) ForIf(
	ctx context.Context, name string, allow func(settings.ScopeKind, domain.Scope) error,
) (channel.Poster, error) {
	return d.driverIf(ctx, name, allow)
}

// PostIf posts one message through a connection judged by allow on the row
// its credential is opened from.
func (d *Drivers) PostIf(
	ctx context.Context, c channel.Conversation, m channel.Message, allow func(settings.ScopeKind, domain.Scope) error,
) (string, error) {
	return channel.NewRouter(d).PostIf(ctx, c, m, allow)
}

// ConversationsIf is Conversations through a connection judged by allow on
// the row its credential is opened from.
func (d *Drivers) ConversationsIf(
	ctx context.Context, name string, allow func(settings.ScopeKind, domain.Scope) error,
) ([]channel.Available, error) {
	driver, err := d.driverIf(ctx, name, allow)
	if err != nil {
		return nil, err
	}
	return listed(driver, name, ctx)
}
