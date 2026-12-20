package slack

import (
	"fmt"

	"github.com/fuseone/agents/internal/channel"
	"github.com/fuseone/agents/internal/domain"
)

/*
What the message looks like.

English, and deliberately so for now: a channel has many readers and no
session, so there is no locale to render in — the console knows who is looking
and this does not. When channels reach the console's settings this becomes the
conversation's own choice rather than the process's.

The run identifier is mono-spaced and never abbreviated. It is what somebody
pastes into the console, and a truncated one costs a round trip.
*/

func summary(m channel.Message) string {
	// A card whose question has been answered says so first. Left as it was,
	// the fallback text and the heading both go on saying a run is waiting,
	// with the answer underneath contradicting them — and the fallback is what
	// a phone notification reads aloud.
	if m.Outcome != "" {
		return answeredBy(m)
	}
	switch m.Event {
	case channel.EventParked:
		if !m.AwaitingDecision {
			// Stopped, and not on anybody. A budget, or retries that stopped
			// helping: saying it waits for a decision would send somebody
			// looking for a button that is not there and should not be.
			return fmt.Sprintf("%s stopped: %s", m.Agent, reasonOr(m.Reason, "no reason recorded"))
		}
		if m.Tool != "" {
			return fmt.Sprintf("%s is waiting for permission to run %s", m.Agent, m.Tool)
		}
		return fmt.Sprintf("%s is waiting for a decision", m.Agent)
	case channel.EventDrifted:
		// Says what did not happen, because that is the surprising half: the
		// first thing a reader will assume is that somebody deployed.
		return fmt.Sprintf("%s changed behaviour with nothing published: %s",
			m.Agent, reasonOr(m.Reason, "corrections stopped holding"))
	case channel.EventFailed:
		return fmt.Sprintf("%s stopped: %s", m.Agent, reasonOr(m.Reason, "no reason recorded"))
	case channel.EventGateRefusal:
		if m.Tool != "" {
			return fmt.Sprintf("A new Gate block appeared for %s", m.Tool)
		}
		return "A new Gate block appeared"
	case channel.EventToolsChanged:
		return toolsChanged(m)
	case "test":
		// Says what it is. A test message that looked like a real one would
		// have somebody opening a run that does not exist.
		return "FuseOne Agents is connected to this conversation. This is a test."
	default:
		return fmt.Sprintf("%s finished", m.Agent)
	}
}

func blocks(m channel.Message, decidable bool) []any {
	out := []any{section(summary(m))}
	if m.Event == channel.EventToolsChanged {
		return append(out, toolsChangedDetail(m)...)
	}
	if m.RunID == "" {
		// A test carries no run, and a fact block naming an empty one would be
		// the first thing a reader tried to look up.
		if m.Scope.Area != "" {
			out = append(out, context_(fmt.Sprintf("Runs in *%s* report here.", m.Scope.Area)))
		}
		return out
	}

	facts := []string{"*Run*\n`" + string(m.RunID) + "`"}
	if m.Scope.Area != "" {
		facts = append(facts, fmt.Sprintf("*Area*\n%s", m.Scope.Area))
	}
	if m.Tool != "" {
		facts = append(facts, "*Action*\n`"+m.Tool+"`")
	}
	if m.Reason != "" {
		facts = append(facts, fmt.Sprintf("*Reason*\n%s", m.Reason))
	}
	out = append(out, fields(facts))

	// Buttons only where an answer could arrive. Everywhere else a link, which
	// is honest: a button that does nothing is the worst kind of interface,
	// and it would be on the message that matters most.
	// A card whose question has an answer offers none. What happened is
	// already the heading — summary says it — and repeating it underneath
	// tells the reader the same thing twice while the facts between them go
	// unread. The facts themselves stay: a closed card that collapsed to a
	// sentence would take the record out of the room it was announced in.
	pending := m.Outcome == "" &&
		decidable && m.AwaitingDecision && m.Event == channel.EventParked && m.AtSeq > 0
	if pending {
		out = append(out, decide(m))
	}
	if m.Link != "" {
		label := "Open the run"
		if pending && approvedOnTheRun(m) {
			label = "Approve on the run"
		}
		out = append(out, context_(fmt.Sprintf("<%s|%s>", m.Link, label)))
	}
	return out
}

// approvedOnTheRun is a call whose approval needs what the run shows and the
// card does not: an agent notice is approved beside the connection and
// conversation it is bound to (NT-022). Refusing it needs nothing more, so
// refusing stays here.
func approvedOnTheRun(m channel.Message) bool {
	return m.Tool == string(domain.ToolNotify)
}

// decide is the pair of buttons, each carrying what it answers and about which
// step. Approving is styled as the primary and refusing is not styled as
// danger: refusing an agent is the ordinary, safe answer, and dressing it in
// red would make the cautious choice look like the destructive one.
func decide(m channel.Message) any {
	elements := []any{
		button("Approve", Decision(m.RunID, m.AtSeq, true), "primary"),
		button("Refuse", Decision(m.RunID, m.AtSeq, false), ""),
	}
	if approvedOnTheRun(m) {
		elements = elements[1:]
	}
	return map[string]any{"type": "actions", "elements": elements}
}

func button(text, value, style string) any {
	el := map[string]any{
		"type":      "button",
		"text":      map[string]any{"type": "plain_text", "text": text},
		"value":     value,
		"action_id": value,
	}
	if style != "" {
		el["style"] = style
	}
	return el
}

func section(text string) any {
	return map[string]any{
		"type": "section",
		"text": map[string]any{"type": "mrkdwn", "text": text},
	}
}

func fields(texts []string) any {
	list := make([]any, 0, len(texts))
	for _, t := range texts {
		list = append(list, map[string]any{"type": "mrkdwn", "text": t})
	}
	return map[string]any{"type": "section", "fields": list}
}

func context_(text string) any {
	return map[string]any{
		"type":     "context",
		"elements": []any{map[string]any{"type": "mrkdwn", "text": text}},
	}
}

func reasonOr(reason, fallback string) string {
	if reason == "" {
		return fallback
	}
	return reason
}

// answeredBy says what became of the question, and who settled it.
//
// Named, because a card that says only "decided" sends the next person to the
// console to find out by whom — and the whole point of announcing an approval
// where people are is that they do not have to.
func answeredBy(m channel.Message) string {
	who := m.DecidedBy
	if who == "" {
		who = "somebody"
	}
	switch m.Outcome {
	case channel.OutcomeApproved:
		return fmt.Sprintf("Approved by %s. The run is continuing.", who)
	case channel.OutcomeRefused:
		return fmt.Sprintf("Refused by %s. The run will not take that action.", who)
	default:
		// Nobody answered it. Saying "refused" would put a decision in
		// somebody's mouth that nobody made.
		return "This is no longer waiting on a decision."
	}
}

/*
answerBlocks renders an announcement that carries the run's own text.

The answer is the message and everything else is provenance: one line naming
the agent, the scope and where the whole record lives. The card's fact fields
would bury the one sentence a person subscribed for under a table about it.

The text goes through outcome() — the same mrkdwn subset the ask path uses —
because it is a document the model wrote: links stay visible and never become
anything Slack acts on.
*/
// answerBlocksFor renders the answer the way this conversation asked for it:
// one dense block by default, or the text's own paragraphs as blocks when the
// conversation opted in. Same characters either way — the partition invariant
// in sections_test.go is the contract.
func answerBlocksFor(c channel.Conversation, m channel.Message) []any {
	if !c.FormattedAnswers {
		return answerBlocks(c, m)
	}
	sections := answerSections(m.Answer, c.AllowedMentions)
	if len(sections) == 0 {
		return answerBlocks(c, m)
	}
	out := make([]any, 0, len(sections)+1)
	for _, text := range sections {
		out = append(out, answerSection(text))
	}
	return append(out, answerProvenance(m))
}

func answerBlocks(c channel.Conversation, m channel.Message) []any {
	return []any{answerSection(answerText(m.Answer, c.AllowedMentions)), answerProvenance(m)}
}

// answerSection is section for the model's own text. Verbatim, so Slack acts on
// what outcome wrote and does not look for names and links of its own in it.
func answerSection(text string) any {
	return map[string]any{
		"type": "section",
		"text": map[string]any{"type": "mrkdwn", "text": text, "verbatim": true},
	}
}

func answerProvenance(m channel.Message) any {
	provenance := fmt.Sprintf("agents: %s · %s", m.Agent, m.Scope.Area)
	if m.Link != "" {
		provenance += fmt.Sprintf(" · <%s|invocation: %s>", m.Link, m.RunID)
	} else {
		provenance += fmt.Sprintf(" · invocation: %s", m.RunID)
	}
	return context_(provenance)
}
