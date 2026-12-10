package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/fuseone/agents/internal/channel"
	"github.com/fuseone/agents/internal/channel/slack"
)

/*
The door an ask arrives at.

Stage 3 of NT-005, and the half of it that is infrastructure rather than
design. Slack wants a 2xx within three seconds and retries what it does not
get, which is why nothing here opens a run: **verify, write it down, commit,
acknowledge.** Opening happens afterwards, from the inbox, and may be a
different process or a later one.

Moving the work off the request would solve the retry and not the crash.
Between acknowledging and opening there is a window, and a process that dies
inside it has told Slack the ask arrived and holds no record that it did — the
sender is satisfied and the question is gone. A failure that reports success is
the worst pair available, and it is the reason this file exists at all rather
than the handler simply calling the opener.
*/

// Arrivals is where an ask waits between arriving and being opened, declared
// here by the consumer.
type Arrivals interface {
	Receive(ctx context.Context, a channel.Arrival) (fresh bool, err error)
}

// WithArrivals wires the inbox.
func (h *ChannelHooks) WithArrivals(inbox Arrivals) *ChannelHooks {
	h.inbox = inbox
	return h
}

// WithWatchRules wires the explicit automation rules for ordinary messages.
func (h *ChannelHooks) WithWatchRules(rules slack.WatchRules) *ChannelHooks {
	h.rules = rules
	return h
}

// WithTicketRoutes wires governed thread admission. Its decision is stored in
// the inbox before this door acknowledges Slack.
func (h *ChannelHooks) WithTicketRoutes(routes channel.TicketRouter) *ChannelHooks {
	h.tickets = routes
	return h
}

// MountEvents wires the path a channel delivers asks to.
//
// Separate from the interaction path on purpose: one carries a decision
// somebody pressed and the other carries something they typed, and they differ
// in everything that matters — what is trusted, what is recorded, and what
// happens on the request.
func (h *ChannelHooks) MountEvents(mux *http.ServeMux) {
	mux.HandleFunc("POST /hooks/channel/{channel}/slack/events", h.slackEvent)
}

func (h *ChannelHooks) slackEvent(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("channel")

	// Read once and verify those exact bytes. A verifier that re-read the body
	// would check one set and let the handler act on another.
	// MaxBytesReader rather than LimitReader: the second truncates silently,
	// and a body cut in half fails signature verification with "unauthorized"
	// — which sends somebody to check a secret that is fine. The pattern the
	// webhook door already uses.
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, bodyLimit))
	if err != nil {
		http.Error(w, "the payload is too large", http.StatusRequestEntityTooLarge)
		return
	}

	held, known := h.bindings.Secrets(r.Context(), name)
	if !known {
		http.Error(w, "no such channel", http.StatusNotFound)
		return
	}
	if err := slack.Verify(r, body, held.Credentials.Signing, h.now()); err != nil {
		h.log.Warn("a channel event was refused", "channel", name, "err", err)
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}

	delivery, err := slack.ReadAnyDelivery(body)
	switch {
	case errors.Is(err, slack.ErrNotAnAsk):
		// Well-formed and not for us: an ordinary message, a bot, an edit.
		// Acknowledged and forgotten, because there is nothing to fix and a
		// retry would deliver the same non-ask forever.
		w.WriteHeader(http.StatusOK)
		return
	case errors.Is(err, slack.ErrMalformedAsk):
		// A mention we could not read. Said out loud rather than acknowledged
		// quietly: nobody sends these on purpose, so somebody wants to know —
		// and a silent 200 makes it invisible to the proxy or the fixture that
		// produced it.
		h.log.Warn("a mention arrived with nothing to act on", "channel", name, "err", err)
		http.Error(w, "the mention carries no conversation", http.StatusBadRequest)
		return
	case err != nil:
		http.Error(w, "unreadable payload", http.StatusBadRequest)
		return
	}

	// The handshake, answered only after the signature checked out: it is the
	// one request where replying to an unverified caller would prove this
	// endpoint exists to anybody who guesses the path.
	if delivery.Challenge != "" {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_ = json.NewEncoder(w).Encode(map[string]string{"challenge": delivery.Challenge})
		return
	}
	if delivery.Kind == slack.DeliveryMention {
		h.markAccountSeen(r.Context(), name, delivery.User, delivery.Conversation)
	}

	if h.inbox == nil {
		// No inbox is a platform that cannot promise to remember the ask, and
		// acknowledging one it will lose is worse than making Slack retry.
		h.log.Error("an ask arrived with no inbox to hold it", "channel", name)
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
		return
	}

	// Everything below is judged by the scope of the connection that verified
	// this request, held from that one read (NT-019).
	arrival := channel.Arrival{
		Channel: name, ConnectionScope: held.Scope, Conversation: delivery.Conversation,
		EventID: delivery.EventID, Message: delivery.Message,
		// Read here, where the vendor's shape is known, and stored as the
		// platform's own. The consumer never learns what Slack looks like.
		AskedBy: delivery.User, Text: delivery.Text, Thread: delivery.Thread,
		Source: delivery.Source, Payload: body,
	}
	if h.tickets != nil && !delivery.FileShare {
		intent, ok, err := h.tickets.Route(r.Context(), channel.TicketCandidate{
			Connection: name, ConnectionScope: held.Scope, Conversation: delivery.Conversation,
			Message: delivery.Message, Thread: delivery.Thread,
			Kind: delivery.Kind, Text: delivery.Text,
			Reaction: delivery.Reaction, Source: delivery.Source,
		})
		if err != nil {
			h.log.Error("could not route a ticket message", "channel", name, "err", err)
			http.Error(w, "unavailable", http.StatusServiceUnavailable)
			return
		}
		if ok {
			arrival.Ticket = &intent
			arrival.AskedBy = delivery.Source.Key()
		}
	}
	// A reaction starts nothing: it either ended a ticket or it is somebody
	// reacting to a message.
	if arrival.Ticket == nil && delivery.Kind == slack.DeliveryReaction {
		w.WriteHeader(http.StatusOK)
		return
	}
	if arrival.Ticket == nil && delivery.Kind == slack.DeliveryMessage {
		if h.rules == nil || !delivery.StartsWatch() {
			w.WriteHeader(http.StatusOK)
			return
		}
		rule, ok, err := h.rules.WatchFor(r.Context(), channel.Via{Name: name, Scope: held.Scope}, delivery.Conversation, delivery.Source)
		if err != nil {
			h.log.Error("could not read a watch rule", "channel", name, "err", err)
			http.Error(w, "unavailable", http.StatusServiceUnavailable)
			return
		}
		// A file share opens a run only where the conversation reads
		// attachments; everywhere else it is dropped as it always was.
		if !ok || (delivery.FileShare && !rule.Attachments) {
			w.WriteHeader(http.StatusOK)
			return
		}
		arrival.Agent = rule.Agent
		arrival.RunAs = rule.RunAs
		arrival.AskedBy = delivery.Source.Key()
	}
	if arrival.AskedBy == "" {
		w.WriteHeader(http.StatusOK)
		return
	}

	fresh, err := h.inbox.Receive(r.Context(), arrival)
	if err != nil {
		// Refused rather than acknowledged. Slack retrying is the correct
		// outcome of a write that did not happen — this is the one failure
		// where the sender doing it again is what we want.
		h.log.Error("an ask could not be written down", "channel", name, "err", err)
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
		return
	}

	// Written and committed. Only now.
	h.log.Info("an ask arrived", "channel", name,
		"conversation", delivery.Conversation, "event", delivery.EventID, "fresh", fresh)
	w.WriteHeader(http.StatusOK)
}
