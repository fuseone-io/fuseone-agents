package admin

import (
	"context"
	"fmt"

	"github.com/fuseone/agents/internal/domain"
	"github.com/fuseone/agents/internal/settings"
)

/*
What the database holds every binding to (migration 0136), said in this package's words.

The checks this package reads under its locks name the refusal a person can act on. They
are not what keeps an account one person, or a binding in its conversation: under
REPEATABLE READ those reads are older than the writer the lock waited for, and an older
binary does not make them at all. The schema's key and foreign key do; a write they refuse
fails, with the database's words.
*/

/*
notLinkedInAConversation refuses to link an account on the connection while it is linked
in any of its conversations, to anybody. To the same person it would be two bindings of
one authority, and removing the one everywhere would leave the room's speaking for them.
*/
func (c *Channels) notLinkedInAConversation(ctx context.Context, conn settings.DB, channelName, account string) error {
	rows, err := c.conversationBindingsOf(ctx, conn, channelName)
	if err != nil {
		return err
	}
	for _, one := range rows {
		if one.Account == account {
			return ErrBoundInAConversation
		}
	}
	return nil
}

// withdrawConversationBindings removes the bindings made in one conversation, recording
// who removed it, before the conversation goes. The schema would take them anyway, with
// nobody named on the trail.
func withdrawConversationBindings(ctx context.Context, conn settings.DB, conversationKey string, by domain.UserID) error {
	if _, err := conn.Exec(ctx, `
		with gone as (
			delete from settings
			where scope_kind = 'installation' and kind = $1
			  and conversation_identity_conversation(name) = $2
			returning name, value
		)
		insert into admin_events (principal_id, action, target, detail)
		select $3, 'channel.identity.unbound', gone.name,
		       jsonb_build_object('reason', 'conversation removed', 'principal', gone.value->>'principal')
		from gone`, string(KindConversationIdentity), conversationKey, string(by)); err != nil {
		return fmt.Errorf("admin: withdraw the bindings in %s: %w", conversationKey, err)
	}
	return nil
}
