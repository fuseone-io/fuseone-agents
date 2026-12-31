package admin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/fuseone/agents/internal/channel"
	"github.com/fuseone/agents/internal/domain"
	"github.com/fuseone/agents/internal/settings"
)

/*
A binding made inside one conversation.

A binding on the connection lets an account speak for its person in every
conversation of the workspace. One made in a conversation lets it speak there and
nowhere else, so a room can be given to people who must not reach the others. It
lends the same authority, so it is made by whoever may bind on the connection,
under the same locks, and one account is one person across both kinds.

Its own kind (migration 0136): a binary that does not know it reads nothing from
it, so an older replica refuses the person rather than reading the row as a
binding for every conversation.
*/

// KindConversationIdentity is the setting that holds one binding in a conversation.
const KindConversationIdentity settings.Kind = "channel_conversation_identity"

var (
	ErrNoConversation          = errors.New("admin: a binding in a conversation needs a conversation the connection has")
	ErrBoundOnTheConnection    = errors.New("admin: this account is already linked on the connection, for every conversation")
	ErrAccountSpeaksForAnother = errors.New("admin: this account is already linked to somebody else")
	ErrBoundInAConversation    = errors.New("admin: this account is linked in a conversation; remove those links before linking it on the connection")
)

// ConversationIdentity is one account, who it speaks for, and the one conversation it
// speaks there in.
type ConversationIdentity struct {
	Channel      string
	Conversation string
	Account      string
	Principal    domain.UserID
	Display      string
}

// conversationIdentityKey names the setting: the conversation's own key, then the account.
func conversationIdentityKey(channelName, conversation, account string) string {
	return channel.ConversationKey(channelName, conversation) + "/" + account
}

// BindInConversation records that an account speaks for a principal in one conversation.
// allow judges the caller where the connection stands, as a binding on it is judged.
func (c *Channels) BindInConversation(
	ctx context.Context, id ConversationIdentity, by domain.UserID, allow func(settings.ScopeKind, domain.Scope) error,
) error {
	if err := bindable(id.Account, id.Principal); err != nil {
		return err
	}
	if strings.TrimSpace(id.Conversation) == "" {
		return ErrNoConversation
	}
	value, err := json.Marshal(map[string]string{
		"channel": id.Channel, "conversation": id.Conversation, "account": id.Account,
		"principal": string(id.Principal), "display": id.Display,
	})
	if err != nil {
		return err
	}
	key := conversationIdentityKey(id.Channel, id.Conversation, id.Account)
	guard := func(ctx context.Context, conn settings.DB) error {
		if err := lockChannel(ctx, conn, id.Channel); err != nil {
			return err
		}
		if err := connectionAllowed(ctx, conn, id.Channel, allow); err != nil {
			return err
		}
		if err := lockIdentity(ctx, conn, identityKey(id.Channel, id.Account)); err != nil {
			return err
		}
		if err := c.conversationOn(ctx, conn, id.Channel, id.Conversation); err != nil {
			return err
		}
		return c.accountFreeFor(ctx, conn, id)
	}
	return writeGuarded(ctx, c.pool, c.settings, guard, folded{
		by: by, scope: domain.Scope{}, action: "channel.identity.bound", target: key,
		set: settings.Setting{
			ScopeKind: settings.ScopeInstallation, Kind: KindConversationIdentity, Name: key,
			Value: value, Enabled: true, UpdatedBy: string(by),
		},
		detail: map[string]any{
			"channel": id.Channel, "conversation": id.Conversation,
			"account": id.Account, "principal": string(id.Principal),
		},
	})
}

// bindable refuses the halves nothing can be inferred from, for either kind of binding.
func bindable(account string, principal domain.UserID) error {
	switch {
	case strings.TrimSpace(account) == "":
		return ErrNoAccount
	case strings.TrimSpace(string(principal)) == "":
		return ErrNoPrincipal
	case strings.Contains(account, "/"):
		return ErrAccountSeparator
	}
	return nil
}

// conversationOn refuses a conversation the connection does not have. The database refuses
// it too (migration 0136); this says so in words.
func (c *Channels) conversationOn(ctx context.Context, conn settings.DB, channelName, id string) error {
	stored, err := c.settings.ListByChannelTx(ctx, conn, channel.KindConversation, channelName)
	if err != nil {
		return fmt.Errorf("admin: read conversations of %s: %w", channelName, err)
	}
	for _, one := range conversationsOf(channelName, stored) {
		if one.ID == id {
			return nil
		}
	}
	return ErrNoConversation
}

/*
accountFreeFor refuses an account that already speaks for somebody else, or for
everybody's conversations, in words a person can act on. Read under the account's
lock, which a binding on the connection takes too; the rule itself is the schema's
(migration 0136), which holds where these reads are older than the lock.
*/
func (c *Channels) accountFreeFor(ctx context.Context, conn settings.DB, id ConversationIdentity) error {
	everywhere, err := c.settings.ListUnderPrefixTx(ctx, conn, KindChannelIdentity, identityKey(id.Channel, id.Account))
	if err != nil {
		return fmt.Errorf("admin: read the binding for %s: %w", id.Account, err)
	}
	for _, row := range everywhere {
		if row.Name == identityKey(id.Channel, id.Account) {
			return ErrBoundOnTheConnection
		}
	}
	return c.speaksOnlyFor(ctx, conn, id.Channel, id.Account, id.Principal)
}

// speaksOnlyFor refuses when a binding of this account in any conversation names somebody
// other than who.
func (c *Channels) speaksOnlyFor(
	ctx context.Context, conn settings.DB, channelName, account string, who domain.UserID,
) error {
	rows, err := c.conversationBindingsOf(ctx, conn, channelName)
	if err != nil {
		return err
	}
	for _, one := range rows {
		if one.Account == account && one.Principal != who {
			return ErrAccountSpeaksForAnother
		}
	}
	return nil
}

// conversationBindingsOf reads every binding in a conversation of one connection.
func (c *Channels) conversationBindingsOf(ctx context.Context, conn settings.DB, channelName string) ([]ChannelIdentity, error) {
	stored, err := c.settings.ListUnderPrefixTx(ctx, conn, KindConversationIdentity, channel.ConversationKey(channelName, ""))
	if err != nil {
		return nil, fmt.Errorf("admin: read the bindings in conversations of %s: %w", channelName, err)
	}
	out := make([]ChannelIdentity, 0, len(stored))
	for _, row := range stored {
		if one, ok := conversationIdentityOfRow(row, channelName); ok {
			out = append(out, one)
		}
	}
	return out, nil
}

/*
conversationIdentityOfRow reads one binding in a conversation, named by its key.

The length prefix of the conversation's key makes the channel exact, so a
connection named under this one's cannot pass for it. A row whose value names
nobody is listed as unreadable, as on the connection, so it can be seen and
removed.
*/
func conversationIdentityOfRow(s settings.Setting, channelName string) (ChannelIdentity, bool) {
	prefix := channel.ConversationKey(channelName, "")
	at := strings.LastIndex(s.Name, "/")
	if !strings.HasPrefix(s.Name, prefix) || at < len(prefix) {
		return ChannelIdentity{}, false
	}
	out := ChannelIdentity{
		Channel: channelName, Conversation: s.Name[len(prefix):at], Account: s.Name[at+1:],
	}
	id, ok := identityFrom(s)
	out.Display = id.Display
	if !ok || id.Principal == "" {
		out.Unreadable = true
		return out, true
	}
	out.Principal = id.Principal
	return out, true
}

// conversationKeyChannel reads the connection out of a binding's key, by the length prefix
// its conversation's key starts with. A key that does not parse names no connection.
func conversationKeyChannel(key string) string {
	n, rest, ok := strings.Cut(key, ":")
	length, err := strconv.Atoi(n)
	if !ok || err != nil || length < 0 || length > len(rest) {
		return ""
	}
	return rest[:length]
}

// UnbindInConversation withdraws an account's binding in one conversation, and nowhere else.
func (c *Channels) UnbindInConversation(
	ctx context.Context, channelName, conversation, account string, by domain.UserID,
	allow func(settings.ScopeKind, domain.Scope) error,
) error {
	key := conversationIdentityKey(channelName, conversation, account)
	tx, err := c.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("admin: begin: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if err := lockChannel(ctx, tx, channelName); err != nil {
		return err
	}
	if err := connectionAllowed(ctx, tx, channelName, allow); err != nil {
		return err
	}
	if err := lockIdentity(ctx, tx, identityKey(channelName, account)); err != nil {
		return err
	}
	err = c.settings.DeleteTx(ctx, tx, settings.ScopeInstallation, domain.Scope{}, KindConversationIdentity, key)
	if err != nil && !errors.Is(err, settings.ErrNotFound) {
		return err
	}
	if err := Record(ctx, tx, Event{
		Principal: by, Action: "channel.identity.unbound", Target: key,
		Detail: map[string]any{"channel": channelName, "conversation": conversation, "account": account},
	}); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// conversationPrincipal answers who an account speaks for in one conversation, from a
// binding made there. Absent is nobody; a row that cannot be read is an error, as on the
// connection.
func (c *ChannelFacts) conversationPrincipal(
	ctx context.Context, channelName, conversation, account string,
) (domain.UserID, bool, error) {
	s, err := c.settings.Get(ctx, settings.ScopeInstallation, domain.Scope{},
		KindConversationIdentity, conversationIdentityKey(channelName, conversation, account))
	if errors.Is(err, settings.ErrNotFound) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("admin: read the binding for %s in %s: %w", account, conversation, err)
	}
	if !s.Enabled {
		return "", false, nil
	}
	id, ok := identityFrom(s)
	if !ok || id.Principal == "" {
		return "", false, fmt.Errorf(
			"admin: the binding for %s in %s on %s is stored and unreadable", account, conversation, channelName)
	}
	return id.Principal, true, nil
}
