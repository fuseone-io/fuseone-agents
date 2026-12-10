package slack

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/fuseone/agents/internal/channel"
)

/*
What the Events API delivers, read as the two things it can be.

A URL verification handshake, which is answered and nothing else, and an event
wrapper carrying the message somebody typed. They arrive on the same path with
the same signature, and telling them apart is the first thing the door does.

Only a mention is read by default. A watched message is a separate
configuration on a conversation: the source is filtered first, and the
authority comes from the rule, never from whoever wrote the Slack line.
*/

// ErrNotAnAsk means the delivery was well-formed and is not something to act
// on: a message this platform does not read, a bot talking to itself, an event
// type nobody subscribed to on purpose.
var ErrNotAnAsk = errors.New("slack: nothing here is an ask")

/*
ErrMalformedAsk means a mention arrived without the parts an ask is made of.

Separate from ErrNotAnAsk because the two deserve different answers. A message
that is legitimately not for us — an ordinary line, a bot, an edit — is
acknowledged and forgotten: there is nothing to fix and a retry would deliver
it forever. A mention with no conversation is something we could not read, and
answering that with a quiet 200 makes it invisible to everybody, including the
proxy or the fixture that produced it.

The same distinction the whole platform keeps: a state is answered, a failure
is reported.
*/
var ErrMalformedAsk = errors.New("slack: a mention with nothing to act on")

// Delivery is one thing that arrived on the events path.
type Delivery struct {
	Kind string
	// Challenge is set when Slack is verifying the URL. Answered verbatim and
	// nothing else happens.
	Challenge string
	// EventID is Slack's own identifier for this delivery, repeated on every
	// retry of it. It is what makes a redelivery cost nothing, and it is not
	// the message: two retries of one message share it, and it appears in no
	// thread.
	EventID string
	// Message is what the channel calls the message somebody typed. This is
	// what a thread is keyed by and what an origin points at.
	Message string

	Conversation string
	User         string
	Source       channel.Source
	Text         string
	// Thread is where a reply belongs: the parent when the ask came inside a
	// thread, and the message itself when it started one.
	Thread string
	// Reaction is the emoji somebody put on a message, without colons. Set on
	// a reaction delivery and empty on every other: it is a name, not text,
	// and nothing reads it as words.
	Reaction string
	// FileShare marks a watched message that arrived because somebody shared
	// a file. It is read only where the conversation opted into attachments:
	// everywhere else the door drops it, as it did before attachments existed.
	FileShare bool
}

/*
StartsWatch says whether an ordinary message may open a run under a watch rule.

Only a message posted straight to the channel. A reply inside a thread belongs
to the message it hangs from: an alerting system that posts its summary and
threads the detail, the platform's own headlined announcement among them
(#166), sends two messages with two event ids, and a watch reading both opens
two runs that answer the same thread twice. The thread parent itself may come
with thread_ts equal to its own ts, and it is still the message that started
the thread.

Mentions and tickets do not ask this: a person mentioning an agent inside a
thread is asking, and a ticket's replies are its conversation.
*/
func (d Delivery) StartsWatch() bool {
	return d.Thread == d.Message
}

const (
	DeliveryMention = "mention"
	DeliveryMessage = "message"
	// DeliveryReaction is somebody reacting to a message. It starts nothing:
	// what it can do is end a request that was already being worked.
	DeliveryReaction = "reaction"
)

type envelope struct {
	Type      string `json:"type"`
	Challenge string `json:"challenge"`
	EventID   string `json:"event_id"`
	Event     struct {
		Type     string `json:"type"`
		Reaction string `json:"reaction"`
		Item     struct {
			Type    string `json:"type"`
			Channel string `json:"channel"`
			TS      string `json:"ts"`
		} `json:"item"`
		Subtype  string `json:"subtype"`
		Channel  string `json:"channel"`
		User     string `json:"user"`
		BotID    string `json:"bot_id"`
		AppID    string `json:"app_id"`
		Text     string `json:"text"`
		TS       string `json:"ts"`
		ThreadTS string `json:"thread_ts"`
		// Read as they arrived. What an alert says may live only here, and
		// what counts as words in them is one decision, made in blocks.go.
		Blocks      json.RawMessage `json:"blocks,omitempty"`
		Attachments json.RawMessage `json:"attachments,omitempty"`
	} `json:"event"`
}

// ReadDelivery reads what arrived, or says it is not an ask.
func ReadDelivery(body []byte) (Delivery, error) {
	return readDelivery(body, false)
}

// ReadAnyDelivery reads mentions and ordinary messages. The caller is
// responsible for checking the ordinary message against a configured watch
// rule before writing it to the inbox.
func ReadAnyDelivery(body []byte) (Delivery, error) {
	return readDelivery(body, true)
}

func readDelivery(body []byte, allowMessages bool) (Delivery, error) {
	var e envelope
	if err := json.Unmarshal(body, &e); err != nil {
		return Delivery{}, fmt.Errorf("slack: unreadable delivery: %w", err)
	}

	if e.Type == "url_verification" {
		// Answered after the signature was checked, never before: a handshake
		// is the one request where answering an unverified caller would prove
		// this endpoint exists to anybody who guesses the path.
		return Delivery{Challenge: e.Challenge}, nil
	}
	if e.Type != "event_callback" || e.EventID == "" {
		return Delivery{}, fmt.Errorf("%w: %q", ErrNotAnAsk, e.Type)
	}

	if e.Event.Type == "message" && allowMessages {
		return ordinaryMessage(e)
	}
	if e.Event.Type == "reaction_added" && allowMessages {
		return reaction(e)
	}
	if e.Event.Type != "app_mention" {
		return Delivery{}, fmt.Errorf("%w: %q", ErrNotAnAsk, e.Event.Type)
	}

	// A bot's own message, or one with a subtype — an edit, a join, a file
	// share. Neither is somebody asking, and reading a bot's mention is how a
	// pair of bots discover each other and never stop.
	if e.Event.BotID != "" || e.Event.Subtype != "" || strings.TrimSpace(e.Event.User) == "" {
		return Delivery{}, fmt.Errorf("%w: not a person speaking", ErrNotAnAsk)
	}

	/*
		A signed payload missing the parts an ask is made of.

		Slack sends these, so this is not defensiveness about Slack: it is
		about everything else that can put a signed body on this path — a
		proxy that rewrote it, a replay of an older API shape, a test fixture
		somebody copied. Read leniently, a message with no channel becomes an
		arrival filed under an empty conversation, which resolves to no scope
		and refuses later, further from the cause.
	*/
	if e.Event.Channel == "" || e.Event.TS == "" {
		return Delivery{}, fmt.Errorf("%w: no conversation or no timestamp", ErrMalformedAsk)
	}

	thread := e.Event.ThreadTS
	if thread == "" {
		thread = e.Event.TS
	}
	return Delivery{
		Kind:         DeliveryMention,
		EventID:      e.EventID,
		Message:      e.Event.TS,
		Conversation: e.Event.Channel,
		User:         e.Event.User,
		Source:       sourceOf(e),
		Text:         messageText(e),
		Thread:       thread,
	}, nil
}

/*
reaction reads somebody putting an emoji on a message.

Only on a message, and only when it was added: a reaction on a file names
nothing this platform keeps, and one taken away is not an instruction — undoing
work by removing an emoji is a path nobody tests and everybody triggers by
accident.
*/
func reaction(e envelope) (Delivery, error) {
	if e.Event.Item.Type != "message" {
		return Delivery{}, fmt.Errorf("%w: a reaction on %q", ErrNotAnAsk, e.Event.Item.Type)
	}
	if strings.TrimSpace(e.Event.User) == "" || strings.TrimSpace(e.Event.Reaction) == "" {
		return Delivery{}, fmt.Errorf("%w: a reaction with no author or no emoji", ErrNotAnAsk)
	}
	if e.Event.Item.Channel == "" || e.Event.Item.TS == "" {
		return Delivery{}, fmt.Errorf("%w: no conversation or no timestamp", ErrMalformedAsk)
	}
	return Delivery{
		Kind:         DeliveryReaction,
		EventID:      e.EventID,
		Message:      e.Event.Item.TS,
		Conversation: e.Event.Item.Channel,
		User:         e.Event.User,
		Source:       channel.Source{User: e.Event.User},
		Reaction:     e.Event.Reaction,
		// A reaction belongs to the message it was put on, which for a ticket
		// is the root its thread hangs from.
		Thread: e.Event.Item.TS,
	}, nil
}

func ordinaryMessage(e envelope) (Delivery, error) {
	// Edits, deletes and joins are not a new alert. Bot messages are the
	// ordinary form an alerting system posts, and a file share is a message
	// with a file on it; both go through to the watch-rule filter, which
	// drops a file share unless the conversation reads attachments.
	if !watchableSubtype(e.Event.Subtype) {
		return Delivery{}, fmt.Errorf("%w: not a plain message", ErrNotAnAsk)
	}
	source := sourceOf(e)
	if source.Key() == "" {
		return Delivery{}, fmt.Errorf("%w: no source", ErrNotAnAsk)
	}
	if e.Event.Channel == "" || e.Event.TS == "" {
		return Delivery{}, fmt.Errorf("%w: no conversation or no timestamp", ErrMalformedAsk)
	}
	thread := e.Event.ThreadTS
	if thread == "" {
		thread = e.Event.TS
	}
	return Delivery{
		Kind:         DeliveryMessage,
		EventID:      e.EventID,
		Message:      e.Event.TS,
		Conversation: e.Event.Channel,
		User:         e.Event.User,
		Source:       source,
		Text:         messageText(e),
		Thread:       thread,
		FileShare:    e.Event.Subtype == "file_share",
	}, nil
}

func watchableSubtype(subtype string) bool {
	return subtype == "" || subtype == "bot_message" || subtype == "file_share"
}

func sourceOf(e envelope) channel.Source {
	return channel.Source{User: e.Event.User, Bot: e.Event.BotID, App: e.Event.AppID}
}
