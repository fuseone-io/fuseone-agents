package channel_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/fuseone/agents/internal/channel"
	"github.com/fuseone/agents/internal/domain"
	"github.com/fuseone/agents/internal/ledger"
	"github.com/fuseone/agents/internal/testdb"
)

/*
Turning an ask into a run.

Scope before agent, agent before ask, ask before run. Each step bounds what the
next may do, and none consults the text for anything the platform decides: the
scope comes from the conversation, never from what somebody wrote in it.

Every refusal is answered where the ask was made. A channel that goes quiet is
indistinguishable from a channel that is broken, and the second time somebody
is ignored they stop asking.
*/

func TestSweep_anAskInAMappedConversation_opensARun(t *testing.T) {
	c, parts := consumerFor(t, "<@U07BOT> triagem esse chamado é sobre boleto")

	opened, err := c.Sweep(t.Context(), time.Minute, 10)
	if err != nil {
		t.Fatalf("Sweep: %v", err)
	}
	if opened != 1 {
		t.Fatalf("opened = %d, want the one ask", opened)
	}

	req := parts.opener.last
	if req.Agent != "triagem" {
		t.Errorf("agent = %q, want triagem", req.Agent)
	}
	// Somebody outside the platform typed this. On an internal channel they
	// are a colleague and the text is still theirs, and the taint check is
	// what stands between a sentence and an effect.
	if !req.Labels.Has(domain.LabelUntrusted) {
		t.Errorf("labels = %v, want the ask marked untrusted", req.Labels)
	}
	// The reply belongs to the message that asked, and nowhere else is a
	// recipient the platform would be choosing.
	if req.Origin == nil || req.Origin.Conversation != "C07-ops" {
		t.Fatalf("origin = %+v, want the conversation sealed", req.Origin)
	}
	// The message somebody typed, never the delivery that carried it: a retry
	// is the same message, and a thread is keyed by the one and not the other.
	if req.Origin.Message != "1786.1" {
		t.Errorf("origin message = %q, want what was typed", req.Origin.Message)
	}
	if req.By != "usr_ana" {
		t.Errorf("on behalf of %q, want the person who asked", req.By)
	}
}

// The ledger holds the structured ask and the sentence, never the sentence
// alone: a run explained a year later as "somebody typed this in a thread" is
// a screenshot.
func TestSweep_theInput_carriesTheAskAndWhoMadeIt(t *testing.T) {
	c, parts := consumerFor(t, "<@U07BOT> triagem esse chamado é sobre boleto")

	if _, err := c.Sweep(t.Context(), time.Minute, 10); err != nil {
		t.Fatalf("Sweep: %v", err)
	}

	var ask struct {
		Text    string `json:"text"`
		AskedBy string `json:"asked_by"`
	}
	if err := json.Unmarshal(parts.opener.last.Input, &ask); err != nil {
		t.Fatalf("the input is not the structured ask: %v", err)
	}
	if ask.Text != "esse chamado é sobre boleto" {
		t.Errorf("text = %q, want the person's own words", ask.Text)
	}
	if ask.AskedBy != "usr_ana" {
		t.Errorf("asked by %q, want the resolved principal", ask.AskedBy)
	}
}

func TestSweep_aWatchedMessage_runsAsTheConfiguredPrincipal(t *testing.T) {
	c, parts := consumerWith(t, "firing alertGatewayRTMInterfaceErrors", func(p *consumerParts) {
		p.arrival.Agent = "triagem"
		p.arrival.RunAs = "usr_opsbot"
		p.arrival.AskedBy = "bot:B-alerts"
		p.arrival.Source = channel.Source{Bot: "B-alerts"}
		p.bindErr = errors.New("a watched message must not read a Slack account binding")
	})

	opened, err := c.Sweep(t.Context(), time.Minute, 10)
	if err != nil {
		t.Fatalf("Sweep: %v", err)
	}
	if opened != 1 {
		t.Fatalf("opened = %d, want the watched alert", opened)
	}
	if parts.opener.last.Agent != "triagem" || parts.opener.last.By != "usr_opsbot" {
		t.Fatalf("request = %+v, want configured agent and principal", parts.opener.last)
	}
	if !parts.opener.last.Labels.Has(domain.LabelUntrusted) {
		t.Errorf("labels = %v, want the alert text tainted", parts.opener.last.Labels)
	}
	var ask struct {
		Text   string `json:"text"`
		Source string `json:"source"`
	}
	if err := json.Unmarshal(parts.opener.last.Input, &ask); err != nil {
		t.Fatalf("input: %v", err)
	}
	if ask.Source != "bot:B-alerts" || ask.Text == "" {
		t.Errorf("input = %+v, want the watched source and text", ask)
	}
}

/*
A conversation bound to an agent needs no name in the message.

The name only ever selected; it never authorised. So the default changes who
runs and nothing else: the ask still runs as the person Slack account is bound
to, never as a principal the conversation configured for watched messages.
*/
func TestSweep_aMentionNamingNoAgent_startsTheConversationsOwnAgent(t *testing.T) {
	c, parts := consumerWith(t, "<@U07BOT> esse chamado é sobre boleto", func(p *consumerParts) {
		p.scopes.agent = "triagem"
	})

	opened, err := c.Sweep(t.Context(), time.Minute, 10)
	if err != nil {
		t.Fatalf("Sweep: %v", err)
	}
	if opened != 1 {
		t.Fatalf("opened = %d, want the bound agent started", opened)
	}
	if parts.opener.last.Agent != "triagem" {
		t.Errorf("agent = %q, want the conversation's own", parts.opener.last.Agent)
	}
	if parts.opener.last.By != "usr_ana" {
		t.Errorf("by = %q, want the person who asked", parts.opener.last.By)
	}
	var ask struct {
		Text string `json:"text"`
	}
	if err := json.Unmarshal(parts.opener.last.Input, &ask); err != nil {
		t.Fatalf("input: %v", err)
	}
	if ask.Text != "esse chamado é sobre boleto" {
		t.Errorf("text = %q, want the whole sentence", ask.Text)
	}
}

/*
A binding to an agent that cannot run here is a misconfiguration, said out loud.

Silently falling back to asking for a name would leave an administrator reading
a screen that says one thing and a channel that does another, and the person in
the conversation carrying the difference.
*/
func TestSweep_aBoundAgentThatCannotStartHere_saysWhichOne(t *testing.T) {
	c, parts := consumerWith(t, "<@U07BOT> esse chamado é sobre boleto", func(p *consumerParts) {
		p.scopes.agent = "folha"
	})

	if _, err := c.Sweep(t.Context(), time.Minute, 10); err != nil {
		t.Fatalf("Sweep: %v", err)
	}
	if parts.opener.calls != 0 {
		t.Fatal("a run opened for an agent that cannot start here")
	}
	if _, err := c.Answer(t.Context(), time.Minute, 10); err != nil {
		t.Fatalf("Answer: %v", err)
	}
	if len(parts.answers.said) != 1 || !strings.Contains(parts.answers.said[0], "folha") {
		t.Errorf("said = %v, want the misconfigured agent named", parts.answers.said)
	}
}

/*
The conversation's agent selects; it never authorises.

An unbound account in a bound conversation is refused exactly as it would be
anywhere else. A default that also supplied authority would turn "an
administrator chose an agent here" into "anybody in this channel may run it",
which is the one thing the binding exists to prevent.
*/
func TestSweep_anUnboundAccountInABoundConversation_isStillRefused(t *testing.T) {
	c, parts := consumerWith(t, "<@U07BOT> esse chamado é sobre boleto", func(p *consumerParts) {
		p.scopes.agent = "triagem"
		p.bound = false
	})

	if _, err := c.Sweep(t.Context(), time.Minute, 10); err != nil {
		t.Fatalf("Sweep: %v", err)
	}
	if parts.opener.calls != 0 {
		t.Fatal("a run opened for an account nobody bound")
	}
	if _, err := c.Answer(t.Context(), time.Minute, 10); err != nil {
		t.Fatalf("Answer: %v", err)
	}
	if len(parts.answers.said) != 1 || !strings.Contains(parts.answers.said[0], "not linked") {
		t.Errorf("said = %v, want the unbound account named", parts.answers.said)
	}
}

/*
A bound conversation starts its own agent and refuses to start another.

The point of binding one is that the conversation decides, and a mention that
reached past it to something else in the scope would make the binding a
suggestion. Refused rather than quietly rerouted: somebody who typed a name
meant it, and running a different agent on their sentence is the confusion this
is supposed to remove.
*/
func TestSweep_aMentionNamingAnotherAgent_isRefusedInABoundConversation(t *testing.T) {
	c, parts := consumerWith(t, "<@U07BOT> reconciliation fecha o mês", func(p *consumerParts) {
		p.scopes.agent = "triagem"
		p.published = append(p.published,
			domain.AgentSummary{ID: "reconciliation", VersionID: "v1", Name: "Reconciliation", Scope: ops})
	})

	if _, err := c.Sweep(t.Context(), time.Minute, 10); err != nil {
		t.Fatalf("Sweep: %v", err)
	}
	if parts.opener.calls != 0 {
		t.Fatal("a run opened for an agent this conversation is not bound to")
	}
	if _, err := c.Answer(t.Context(), time.Minute, 10); err != nil {
		t.Fatalf("Answer: %v", err)
	}
	if len(parts.answers.said) != 1 || !strings.Contains(parts.answers.said[0], "triagem") {
		t.Errorf("said = %v, want the conversation's own agent named", parts.answers.said)
	}
}

// Naming the agent the conversation is bound to still works, and the name is
// still consumed. An operator who learned to type it should not have to unlearn
// it, and the word must not turn up at the start of the ask.
func TestSweep_aMentionNamingTheBoundAgent_startsItWithoutTheName(t *testing.T) {
	c, parts := consumerWith(t, "<@U07BOT> triagem esse chamado é sobre boleto", func(p *consumerParts) {
		p.scopes.agent = "triagem"
	})

	opened, err := c.Sweep(t.Context(), time.Minute, 10)
	if err != nil {
		t.Fatalf("Sweep: %v", err)
	}
	if opened != 1 || parts.opener.last.Agent != "triagem" {
		t.Fatalf("opened = %d, agent = %q", opened, parts.opener.last.Agent)
	}
	var ask struct {
		Text string `json:"text"`
	}
	if err := json.Unmarshal(parts.opener.last.Input, &ask); err != nil {
		t.Fatalf("input: %v", err)
	}
	if ask.Text != "esse chamado é sobre boleto" {
		t.Errorf("text = %q, want the name consumed", ask.Text)
	}
}

// An unbound conversation is unchanged: the scope's agents are all addressable
// and the name is required. Every installation configured before this is one.
func TestSweep_anUnboundConversation_stillStartsAnyAgentTheScopePublishes(t *testing.T) {
	c, parts := consumerWith(t, "<@U07BOT> reconciliation fecha o mês", func(p *consumerParts) {
		p.published = append(p.published,
			domain.AgentSummary{ID: "reconciliation", VersionID: "v1", Name: "Reconciliation", Scope: ops})
	})

	opened, err := c.Sweep(t.Context(), time.Minute, 10)
	if err != nil {
		t.Fatalf("Sweep: %v", err)
	}
	if opened != 1 || parts.opener.last.Agent != "reconciliation" {
		t.Fatalf("opened = %d, agent = %q, want the agent that was named",
			opened, parts.opener.last.Agent)
	}
}

/*
A conversation that only watches its configured sources starts nothing from a
mention.

Neither door filters a mention by the conversation's mode — they cannot reply,
and a channel that answers nothing is indistinguishable from a broken one — so
the boundary is held here, where the configuration is already read and the
person who mentioned the bot can be told why nothing happened.
*/
func TestSweep_aMentionInAWatchOnlyConversation_startsNothingAndSaysWhy(t *testing.T) {
	c, parts := consumerWith(t, "<@U07BOT> triagem esse chamado", func(p *consumerParts) {
		p.scopes.mode = channel.ConversationWatch
		p.scopes.agent = "triagem"
	})

	if _, err := c.Sweep(t.Context(), time.Minute, 10); err != nil {
		t.Fatalf("Sweep: %v", err)
	}
	if parts.opener.calls != 0 {
		t.Fatal("a mention started a run in a conversation that only watches sources")
	}
	if _, err := c.Answer(t.Context(), time.Minute, 10); err != nil {
		t.Fatalf("Answer: %v", err)
	}
	if len(parts.answers.said) != 1 || !strings.Contains(parts.answers.said[0], "sources") {
		t.Errorf("said = %v, want the mode explained", parts.answers.said)
	}
}

// Both keeps both. The watched half is configuration and the mention half is a
// person, and enabling the first must not disable the second.
/*
And it is refused before anything is enumerated.

A mention this conversation does not accept must not cost a walk of the
catalogue, and must not become a pending ask when the catalogue is away: the
answer does not depend on what is published, so waiting for the registry would
leave somebody unanswered over a question already settled.
*/
func TestSweep_aMentionTheModeRefuses_doesNotReadTheCatalogue(t *testing.T) {
	c, parts := consumerWith(t, "<@U07BOT> triagem esse chamado", func(p *consumerParts) {
		p.scopes.mode = channel.ConversationWatch
		p.scopes.agent = "triagem"
		p.publishedErr = errors.New("the registry is away")
	})

	if _, err := c.Sweep(t.Context(), time.Minute, 10); err != nil {
		t.Fatalf("Sweep: %v", err)
	}
	if parts.listCalls != 0 {
		t.Errorf("listed the catalogue %d times for a mention the mode refuses", parts.listCalls)
	}
	if _, err := c.Answer(t.Context(), time.Minute, 10); err != nil {
		t.Fatalf("Answer: %v", err)
	}
	if len(parts.answers.said) != 1 {
		t.Fatalf("said = %v, want the refusal delivered rather than left pending", parts.answers.said)
	}
}

func TestSweep_aMentionInABothConversation_stillStarts(t *testing.T) {
	c, parts := consumerWith(t, "<@U07BOT> esse chamado é sobre boleto", func(p *consumerParts) {
		p.scopes.mode = channel.ConversationBoth
		p.scopes.agent = "triagem"
	})

	opened, err := c.Sweep(t.Context(), time.Minute, 10)
	if err != nil {
		t.Fatalf("Sweep: %v", err)
	}
	if opened != 1 || parts.opener.last.Agent != "triagem" {
		t.Fatalf("opened = %d, agent = %q", opened, parts.opener.last.Agent)
	}
}

/*
A mention with no words and nothing around it is not an ask.

Opening a run for it spends a model call on a question nobody asked, and
somebody who hit send early is far likelier than somebody who meant it. Said
back rather than dropped, so the person knows the bot heard them.
*/
func TestSweep_aBareMentionStartingItsOwnThread_startsNothingAndSaysWhy(t *testing.T) {
	c, parts := consumerWith(t, "<@U07BOT>", func(p *consumerParts) {
		p.scopes.agent = "triagem"
	})

	if _, err := c.Sweep(t.Context(), time.Minute, 10); err != nil {
		t.Fatalf("Sweep: %v", err)
	}
	if parts.opener.calls != 0 {
		t.Fatal("a run opened for a mention that asked nothing")
	}
	if _, err := c.Answer(t.Context(), time.Minute, 10); err != nil {
		t.Fatalf("Answer: %v", err)
	}
	if len(parts.answers.said) != 1 || !strings.Contains(parts.answers.said[0], "Say what you need") {
		t.Errorf("said = %v, want the person told what to do", parts.answers.said)
	}
}

/*
Being in a thread is not context. Having some is.

A thread the conversation never opted into reading, or one the vendor would not
give us, leaves the agent exactly as empty-handed as a mention on its own — and
the run is paid for either way.
*/
func TestSweep_aBareMentionInAThreadWithNothingInIt_startsNothing(t *testing.T) {
	c, parts := consumerWith(t, "<@U07BOT>", func(p *consumerParts) {
		p.scopes.agent = "triagem"
		p.arrival.Thread = "1785.0"
	})

	if _, err := c.Sweep(t.Context(), time.Minute, 10); err != nil {
		t.Fatalf("Sweep: %v", err)
	}
	if parts.opener.calls != 0 {
		t.Fatal("a run opened for a mention with no words and no context")
	}
	if _, err := c.Answer(t.Context(), time.Minute, 10); err != nil {
		t.Fatalf("Answer: %v", err)
	}
	if len(parts.answers.said) != 1 || !strings.Contains(parts.answers.said[0], "Say what you need") {
		t.Errorf("said = %v, want the person told what to do", parts.answers.said)
	}
}

// A thread about a run the platform itself posted is a question: the record
// names that run, and the agent can go and read it.
func TestSweep_aBareMentionInAThreadAboutARun_startsTheBoundAgent(t *testing.T) {
	c, parts := consumerWith(t, "<@U07BOT>", func(p *consumerParts) {
		p.scopes.agent = "triagem"
		p.arrival.Thread = "1785.0"
		p.subjects.run = "run-42"
	})

	opened, err := c.Sweep(t.Context(), time.Minute, 10)
	if err != nil {
		t.Fatalf("Sweep: %v", err)
	}
	if opened != 1 || parts.opener.last.Agent != "triagem" {
		t.Fatalf("opened = %d, agent = %q, want the run taken as the ask",
			opened, parts.opener.last.Agent)
	}
}

// So is a thread whose messages were actually read.
func TestSweep_aBareMentionInAThreadThatWasRead_startsTheBoundAgent(t *testing.T) {
	c, _ := consumerWith(t, "<@U07BOT>", func(p *consumerParts) {
		p.scopes.agent = "triagem"
		p.arrival.Thread = "1785.0"
		p.threadPolicy.include = true
		p.threads.context = channel.ThreadContext{
			Messages: []channel.ThreadMessage{{Ref: "1785.0", Text: "o boleto voltou"}},
		}
	})

	if opened, err := c.Sweep(t.Context(), time.Minute, 10); err != nil || opened != 1 {
		t.Fatalf("opened = %d, err = %v, want the thread taken as the ask", opened, err)
	}
}

// A thread the vendor would not give us is not context. The record says
// unavailable, and an agent cannot read a sentence that is not there.
func TestSweep_aBareMentionInAThreadThatCouldNotBeRead_startsNothing(t *testing.T) {
	c, parts := consumerWith(t, "<@U07BOT>", func(p *consumerParts) {
		p.scopes.agent = "triagem"
		p.arrival.Thread = "1785.0"
		p.threadPolicy.include = true
		p.threads.err = errors.New("missing_scope: channels:history")
	})

	if _, err := c.Sweep(t.Context(), time.Minute, 10); err != nil {
		t.Fatalf("Sweep: %v", err)
	}
	if parts.opener.calls != 0 {
		t.Fatal("a run opened on a thread nobody could read")
	}
}

/*
A watched message with nothing in it starts nothing either.

The rule is about what reaches the agent, not about who sent it. An alerting
system that leaves `text` empty has its words read out of its blocks by the
Slack adapter, so what arrives here empty is a message that really said
nothing — and a run with no input is a model call paid for with no question.
*/
func TestSweep_aWatchedMessageWithNothingInIt_startsNothing(t *testing.T) {
	c, parts := consumerWith(t, "", func(p *consumerParts) {
		p.arrival.Agent = "triagem"
		p.arrival.RunAs = "usr_opsbot"
		p.arrival.AskedBy = "bot:B-alerts"
		p.arrival.Source = channel.Source{Bot: "B-alerts"}
	})

	if _, err := c.Sweep(t.Context(), time.Minute, 10); err != nil {
		t.Fatalf("Sweep: %v", err)
	}
	if parts.opener.calls != 0 {
		t.Fatal("a run opened for a watched message with no words in it")
	}
}

// A watched message that does say something starts its agent, and the words
// travel. This is the shape the Slack adapter produces from an alert whose
// content lives in blocks.
func TestSweep_aWatchedMessageWithWordsFromItsBlocks_startsItsAgent(t *testing.T) {
	c, parts := consumerWith(t, "FIRING: GatewayRTMInterfaceErrors", func(p *consumerParts) {
		p.arrival.Agent = "triagem"
		p.arrival.RunAs = "usr_opsbot"
		p.arrival.AskedBy = "bot:B-alerts"
		p.arrival.Source = channel.Source{Bot: "B-alerts"}
	})

	opened, err := c.Sweep(t.Context(), time.Minute, 10)
	if err != nil {
		t.Fatalf("Sweep: %v", err)
	}
	if opened != 1 || parts.opener.last.Agent != "triagem" {
		t.Fatalf("opened = %d, agent = %q, want the alert started",
			opened, parts.opener.last.Agent)
	}
	var ask struct {
		Text string `json:"text"`
	}
	if err := json.Unmarshal(parts.opener.last.Input, &ask); err != nil {
		t.Fatalf("input: %v", err)
	}
	if ask.Text != "FIRING: GatewayRTMInterfaceErrors" {
		t.Errorf("text = %q, want the alert available to the run", ask.Text)
	}
}

func TestSweep_anAskNamingNoAgent_isAnsweredInTheConversation(t *testing.T) {
	c, parts := consumerFor(t, "<@U07BOT> alguém aí?")

	if _, err := c.Sweep(t.Context(), time.Minute, 10); err != nil {
		t.Fatalf("Sweep: %v", err)
	}

	if parts.opener.calls != 0 {
		t.Error("a run opened for an ask that named no agent")
	}
	if _, err := c.Answer(t.Context(), time.Minute, 10); err != nil {
		t.Fatalf("Answer: %v", err)
	}
	if len(parts.answers.said) != 1 {
		t.Fatalf("said = %v, want one answer", parts.answers.said)
	}
	// The refusal teaches. Nobody reads documentation before typing in a chat.
	if !strings.Contains(parts.answers.said[0], "triagem") {
		t.Errorf("answer = %q, want it to name what is startable", parts.answers.said[0])
	}
}

/*
An account nobody bound speaks for nobody.

A run acts on somebody's behalf, and running as nobody is how an ask acquires
authority no person holds. Refused by name: "something went wrong" would send
an operator to debug a platform working exactly as intended.
*/
func TestSweep_anUnboundAccount_opensNothingAndSaysWhy(t *testing.T) {
	c, parts := consumerFor(t, "<@U07BOT> triagem algo")
	parts.bound = false

	if _, err := c.Sweep(t.Context(), time.Minute, 10); err != nil {
		t.Fatalf("Sweep: %v", err)
	}

	if parts.opener.calls != 0 {
		t.Error("a run opened on behalf of nobody")
	}
	if _, err := c.Answer(t.Context(), time.Minute, 10); err != nil {
		t.Fatalf("Answer: %v", err)
	}
	if len(parts.answers.said) != 1 || !strings.Contains(parts.answers.said[0], "not linked") {
		t.Errorf("said = %v, want the reason named", parts.answers.said)
	}
}

// A conversation nobody mapped starts nothing, and the person is told it is an
// operator's job rather than left wondering.
func TestSweep_aConversationSpeakingForNoScope_saysSo(t *testing.T) {
	c, parts := consumerFor(t, "<@U07BOT> triagem algo")
	// The sentinel, not a lookalike: a plain error from this stub now means
	// the lookup failed, which is a retry rather than something to tell
	// anybody. That distinction is the point of the test below it.
	parts.scopes.err = channel.ErrNoConversation

	if _, err := c.Sweep(t.Context(), time.Minute, 10); err != nil {
		t.Fatalf("Sweep: %v", err)
	}

	if parts.opener.calls != 0 {
		t.Error("a run opened from an unmapped conversation")
	}
	if _, err := c.Answer(t.Context(), time.Minute, 10); err != nil {
		t.Fatalf("Answer: %v", err)
	}
	if len(parts.answers.said) != 1 {
		t.Errorf("said = %v, want the person told", parts.answers.said)
	}
}

// An agent that never declared willingness is not startable, however the
// conversations are mapped.
func TestSweep_anAgentThatNeverDeclaredIt_isNotStartable(t *testing.T) {
	c, parts := consumerFor(t, "<@U07BOT> triagem algo")
	parts.willing = false

	if _, err := c.Sweep(t.Context(), time.Minute, 10); err != nil {
		t.Fatalf("Sweep: %v", err)
	}

	if parts.opener.calls != 0 {
		t.Error("an agent that declared nothing was started by a message")
	}
}

/*
A reply inside a thread the platform itself posted resolves to that run.

The boundary of what the platform is entitled to claim it knows. Anything else
stays absent, which leaves the agent to go and search — a tool call somebody
can audit rather than a guess this edge made silently.
*/
func TestSweep_aReplyInOurOwnThread_carriesTheSubject(t *testing.T) {
	c, parts := consumerWith(t, "<@U07BOT> triagem investiga isso", func(p *consumerParts) {
		// A reply inside a thread the platform started: the thread is another
		// message, not this one.
		p.arrival.Thread = "1700.0"
		p.subjects.run = "run-alerta"
	})

	if _, err := c.Sweep(t.Context(), time.Minute, 10); err != nil {
		t.Fatalf("Sweep: %v", err)
	}

	var ask struct {
		Subject *struct {
			Run string `json:"run"`
		} `json:"subject"`
	}
	if err := json.Unmarshal(parts.opener.last.Input, &ask); err != nil {
		t.Fatalf("input: %v", err)
	}
	if ask.Subject == nil || ask.Subject.Run != "run-alerta" {
		t.Errorf("subject = %+v, want the run the thread is about", ask.Subject)
	}
}

func TestSweep_aReplyInSomebodyElsesThread_carriesNoSubject(t *testing.T) {
	c, parts := consumerWith(t, "<@U07BOT> triagem investiga isso", func(p *consumerParts) {
		p.arrival.Thread = "9999.9"
		p.subjects.found = false
	})

	if _, err := c.Sweep(t.Context(), time.Minute, 10); err != nil {
		t.Fatalf("Sweep: %v", err)
	}

	if strings.Contains(string(parts.opener.last.Input), "subject") {
		t.Errorf("input = %s, want no subject invented", parts.opener.last.Input)
	}
}

func TestSweep_aReplyInSomebodyElsesThread_canCarryThreadContext(t *testing.T) {
	c, parts := consumerWith(t, "<@U07BOT> triagem investiga isso", func(p *consumerParts) {
		p.arrival.Thread = "9999.9"
		p.subjects.found = false
		p.threadPolicy.include = true
		p.threads.context = channel.ThreadContext{
			Messages: []channel.ThreadMessage{{
				Ref: "9999.9", Source: "app:A-alerts",
				Text: "firing alertGatewayRTMInterfaceErrors",
			}},
		}
	})

	if _, err := c.Sweep(t.Context(), time.Minute, 10); err != nil {
		t.Fatalf("Sweep: %v", err)
	}

	var ask struct {
		Thread *channel.ThreadContext `json:"thread"`
	}
	if err := json.Unmarshal(parts.opener.last.Input, &ask); err != nil {
		t.Fatalf("input: %v", err)
	}
	if ask.Thread == nil || len(ask.Thread.Messages) != 1 {
		t.Fatalf("thread = %+v, want the configured thread context", ask.Thread)
	}
	if ask.Thread.Conversation != "C07-ops" || ask.Thread.Thread != "9999.9" {
		t.Errorf("thread = %+v, want the conversation and thread named", ask.Thread)
	}
	if got := ask.Thread.Messages[0].Text; got != "firing alertGatewayRTMInterfaceErrors" {
		t.Errorf("thread text = %q", got)
	}
}

func TestSweep_threadContextIsNotReadWithoutTheConversationOptIn(t *testing.T) {
	c, parts := consumerWith(t, "<@U07BOT> triagem investiga isso", func(p *consumerParts) {
		p.arrival.Thread = "9999.9"
		p.subjects.found = false
		p.threads.err = errors.New("thread context should not have been read")
	})

	if _, err := c.Sweep(t.Context(), time.Minute, 10); err != nil {
		t.Fatalf("Sweep: %v", err)
	}

	if parts.threads.calls != 0 {
		t.Fatal("thread context was read without the conversation choosing it")
	}
	if strings.Contains(string(parts.opener.last.Input), "thread") {
		t.Errorf("input = %s, want no thread context", parts.opener.last.Input)
	}
}

func TestSweep_threadContextReadFailureIsVisibleInTheInput(t *testing.T) {
	c, parts := consumerWith(t, "<@U07BOT> triagem investiga isso", func(p *consumerParts) {
		p.arrival.Thread = "9999.9"
		p.subjects.found = false
		p.threadPolicy.include = true
		p.threads.err = errors.New("slack: refused: missing_scope (the app needs channels:history)")
	})

	if _, err := c.Sweep(t.Context(), time.Minute, 10); err != nil {
		t.Fatalf("Sweep: %v", err)
	}

	var ask struct {
		Thread *channel.ThreadContext `json:"thread"`
	}
	if err := json.Unmarshal(parts.opener.last.Input, &ask); err != nil {
		t.Fatalf("input: %v", err)
	}
	if ask.Thread == nil || !strings.Contains(ask.Thread.Unavailable, "channels:history") {
		t.Fatalf("thread = %+v, want the Slack scope problem visible", ask.Thread)
	}
}

// --- the harness ------------------------------------------------------------

type consumerParts struct {
	inbox        *channel.Inbox
	arrival      channel.Arrival
	scopes       *conversationStub
	subjects     *subjectStub
	threadPolicy *threadPolicyStub
	threads      *threadReaderStub
	attachPolicy *attachmentPolicyStub
	attachments  *attachmentReaderStub
	opener       *openerSpy
	answers      *answerSpy
	published    []domain.AgentSummary
	publishedErr error
	listCalls    int
	bound        bool
	bindErr      error
	willing      bool
	// asker is who the bound account is now, with what they hold (NT-026).
	asker    domain.Principal
	askerErr error
	// logs is where the consumer writes; nowhere unless a test reads it.
	logs io.Writer
}

func consumerFor(t *testing.T, said string) (*channel.Consumer, *consumerParts) {
	return consumerWith(t, said, nil)
}

// consumerWith lets a test change the arrival before it is written down. The
// inbox refuses a second delivery of the same event, which is the whole point
// of it — so a helper that seeded first and mutated after would be testing the
// row it did not change.
func consumerWith(
	t *testing.T, said string, tweak func(*consumerParts),
) (*channel.Consumer, *consumerParts) {
	t.Helper()
	p := &consumerParts{
		inbox:        freshInbox(t),
		scopes:       &conversationStub{scope: domain.Scope{Company: "acme", Area: "ops"}},
		subjects:     &subjectStub{found: true},
		threadPolicy: &threadPolicyStub{},
		threads:      &threadReaderStub{},
		attachPolicy: &attachmentPolicyStub{},
		attachments:  &attachmentReaderStub{},
		opener:       &openerSpy{},
		answers:      &answerSpy{},
		published: []domain.AgentSummary{
			{ID: "triagem", VersionID: "v1", Name: "Triagem de chamados", Scope: ops},
		},
		bound:   true,
		willing: true,
		asker:   askerHolding(domain.RoleAuthor, ops),
		arrival: channel.Arrival{
			// A delivery id and a message id that are not the same string,
			// because in a real channel they never are. They were, in the
			// first version of this fixture, and it hid the origin sealing a
			// retry rather than what somebody typed.
			Channel: "acme-slack", Conversation: "C07-ops",
			EventID: "Ev123", Message: "1786.1",
			AskedBy: "U9", Text: said, Thread: "1786.1",
			Payload: []byte(`{}`),
		},
	}
	if tweak != nil {
		tweak(p)
	}
	reseed(t, p)
	if p.logs == nil {
		p.logs = io.Discard
	}

	c := channel.NewConsumer(p.inbox, "worker-1", slog.New(slog.NewTextHandler(p.logs, nil))).
		With(p.scopes, p, p, p.subjects, p.opener, p.answers).
		WithThreadContext(p.threadPolicy, p.threads).
		WithAttachments(p.attachPolicy, p.attachments).
		Binding(func(_ context.Context, _, _ string) (domain.UserID, bool, error) {
			return "usr_ana", p.bound, p.bindErr
		}).
		WithDirectory(p).
		WithKeys(ledger.NewPostgres(testdb.Pool(t)))
	return c, p
}

// consumerLike is a second consumer over the same inbox and the same stubs,
// with an owner of its own. Two workers on one installation, which is the
// arrangement every claim and every ceiling has to survive.
func consumerLike(t *testing.T, p *consumerParts, owner string) *channel.Consumer {
	t.Helper()
	return channel.NewConsumer(p.inbox, owner, slog.New(slog.NewTextHandler(io.Discard, nil))).
		With(p.scopes, p, p, p.subjects, p.opener, p.answers).
		WithThreadContext(p.threadPolicy, p.threads).
		WithAttachments(p.attachPolicy, p.attachments).
		Binding(func(_ context.Context, _, _ string) (domain.UserID, bool, error) {
			return "usr_ana", p.bound, p.bindErr
		}).
		WithDirectory(p).
		WithKeys(ledger.NewPostgres(testdb.Pool(t)))
}

func reseed(t *testing.T, p *consumerParts) {
	t.Helper()
	if _, err := p.inbox.Receive(t.Context(), p.arrival); err != nil {
		t.Fatalf("Receive: %v", err)
	}
}

func (p *consumerParts) List(context.Context, domain.Scope, bool) ([]domain.AgentSummary, error) {
	p.listCalls++
	return p.published, p.publishedErr
}

func (p *consumerParts) PrincipalByID(_ context.Context, id domain.UserID) (domain.Principal, error) {
	who := p.asker
	who.ID = id
	return who, p.askerErr
}

// ops is the area every fixture lives in unless a test says otherwise.
var ops = domain.Scope{Company: "acme", Area: "ops"}

// askerHolding is a person with one role in one scope.
func askerHolding(role domain.Role, scope domain.Scope) domain.Principal {
	return domain.Principal{
		Kind:   domain.PrincipalUser,
		Grants: []domain.Grant{{Role: role, Scope: scope}},
	}
}

func (p *consumerParts) StartableFromConversation(
	context.Context, domain.AgentID, domain.VersionID,
) (bool, error) {
	return p.willing, nil
}

type conversationStub struct {
	scope  domain.Scope
	agent  domain.AgentID
	mode   string
	askers []domain.UserID
	err    error
}

func (s *conversationStub) Resolve(context.Context, channel.Via, string) (channel.Mapped, error) {
	return channel.Mapped{
		Scope: s.scope, Agent: s.agent,
		Mode:   channel.ConversationMode(s.mode),
		Askers: s.askers,
	}, s.err
}

type subjectStub struct {
	run   domain.RunID
	found bool
}

func (s *subjectStub) AboutRun(context.Context, string, string, string) (domain.RunID, bool, error) {
	return s.run, s.found && s.run != "", nil
}

type threadPolicyStub struct {
	include bool
	err     error
}

func (s *threadPolicyStub) IncludeThreadContext(context.Context, channel.Via, string) (bool, error) {
	return s.include, s.err
}

type threadReaderStub struct {
	calls   int
	context channel.ThreadContext
	err     error
}

func (r *threadReaderStub) Thread(
	context.Context, string, string, string, string,
) (channel.ThreadContext, error) {
	r.calls++
	return r.context, r.err
}

type openerSpy struct {
	calls int
	last  channel.Request
	err   error
}

func (o *openerSpy) Open(_ context.Context, req channel.Request) (channel.Opened, error) {
	o.calls++
	o.last = req
	if o.err != nil {
		return channel.Opened{}, o.err
	}
	return channel.Opened{RunID: "run_new", Created: true}, nil
}

type answerSpy struct {
	said     []string
	to       []string
	outcomes []string
	err      error
}

func (a *answerSpy) Reply(_ context.Context, _, conversation, thread, text string) error {
	if a.err != nil {
		return a.err
	}
	a.said = append(a.said, text)
	a.to = append(a.to, conversation+"/"+thread)
	return nil
}

func (a *answerSpy) ReplyOutcome(_ context.Context, _, _, _, text string) error {
	if a.err != nil {
		return a.err
	}
	a.outcomes = append(a.outcomes, text)
	return nil
}

/*
A refusal nobody could deliver stays owed.

Both orderings of "record" and "reply" are wrong, and this is the shape that
needs neither to give: recording proves ownership and leaves a debt, and the
debt is claimed and delivered on its own. A driver that was away does not turn
a refusal into silence.
*/
func TestAnswer_theDriverIsAway_theRefusalStaysOwed(t *testing.T) {
	c, parts := consumerWith(t, "<@U07BOT> alguém aí?", func(p *consumerParts) {
		p.answers.err = errors.New("slack is away")
	})

	if _, err := c.Sweep(t.Context(), time.Minute, 10); err != nil {
		t.Fatalf("Sweep: %v", err)
	}
	// Claimed with a lease already over, so what is asserted is the debt
	// surviving rather than how long it stays reserved.
	if _, err := c.Answer(t.Context(), -time.Minute, 10); err == nil {
		t.Fatal("a refusal nobody received was reported as said")
	}

	owed, err := parts.inbox.Owed(t.Context(), "worker-2", time.Minute, 10)
	if err != nil {
		t.Fatalf("Owed: %v", err)
	}
	if len(owed) != 1 {
		t.Error("the debt was cleared without anybody being told")
	}
	if owed[0].Detail == "" {
		t.Error("the debt carries no reason, so nothing can be said")
	}
	contended, err := parts.inbox.Owed(t.Context(), "worker-3", time.Minute, 10)
	if err != nil {
		t.Fatalf("contending Owed: %v", err)
	}
	if len(contended) != 0 {
		t.Errorf("another worker claimed a leased refusal: %+v", contended)
	}
}

/*
The sweep does not talk.

This is the property that closes the window. A reply sent while deciding goes
out before ownership is proven, so a worker whose lease lapsed posts a refusal
the worker that replaced it posts again. Deciding now only records — which only
its holder can do — and saying is claimed separately, so there is no arrangement
in which a lapsed worker speaks.
*/
func TestSweep_decidingARefusal_saysNothingYet(t *testing.T) {
	c, parts := consumerWith(t, "<@U07BOT> alguém aí?", nil)

	if _, err := c.Sweep(t.Context(), time.Minute, 10); err != nil {
		t.Fatalf("Sweep: %v", err)
	}

	if len(parts.answers.said) != 0 {
		t.Errorf("said = %v, want the sweep silent", parts.answers.said)
	}

	// And the debt is there to be delivered by whoever picks it up.
	if _, err := c.Answer(t.Context(), time.Minute, 10); err != nil {
		t.Fatalf("Answer: %v", err)
	}
	if len(parts.answers.said) != 1 {
		t.Errorf("said = %v, want the refusal delivered", parts.answers.said)
	}
}

// A consumer missing something it cannot work without says so, and says all of
// it: an operator fixing configuration one error at a time restarts a worker
// once per thing they could have been told at the start.
func TestSweep_missingItsWiring_saysWhatIsMissing(t *testing.T) {
	c := channel.NewConsumer(nil, "worker-1", slog.New(slog.NewTextHandler(io.Discard, nil)))

	_, err := c.Sweep(t.Context(), time.Minute, 10)
	if !errors.Is(err, channel.ErrNotWired) {
		t.Fatalf("err = %v, want ErrNotWired", err)
	}
	for _, part := range []string{"an inbox", "an opener", "a way to answer"} {
		if !strings.Contains(err.Error(), part) {
			t.Errorf("err = %v, want it to name %q", err, part)
		}
	}
}

// Two asks that differ only in a separator are two asks. A channel is a name
// somebody typed into a form, so a key joined with punctuation is a key two
// different asks can share — and the run it names is somebody else's.
func TestAskKey_partsThatWouldJoinAlike_keepTheirOwnKeys(t *testing.T) {
	t.Parallel()

	first := channel.AskKey(channel.Arrival{Channel: "acme:slack", Conversation: "C1", EventID: "Ev1"})
	second := channel.AskKey(channel.Arrival{Channel: "acme", Conversation: "slack:C1", EventID: "Ev1"})

	if first == second {
		t.Errorf("two different asks share the key %s", first)
	}
}

/*
A database that was away is not a refusal.

`open` used to answer with one string for both, so a read that failed closed
the ask and told the person their question had been refused — definitively, in
a message they would act on. The ask was fine and this side was not.

Left pending, so a sweep that works picks it up. The person is told nothing,
which is right: there is nothing to tell them yet.
*/
func TestSweep_aFailureOnThisSide_leavesTheAskPending(t *testing.T) {
	c, parts := consumerWith(t, "<@U07BOT> triagem algo", func(p *consumerParts) {
		p.scopes.err = errors.New("the database is away")
	})

	if _, err := c.Sweep(t.Context(), -time.Minute, 10); err == nil {
		t.Fatal("a failure was reported as work done")
	}
	if len(parts.answers.said) != 0 {
		t.Errorf("said = %v, want nothing said about our own failure", parts.answers.said)
	}

	again, err := parts.inbox.Claim(t.Context(), "worker-2", time.Minute, 10)
	if err != nil {
		t.Fatalf("Claim: %v", err)
	}
	if len(again) != 1 {
		t.Error("the ask was closed by a failure that had nothing to do with it")
	}
}

// And a conversation nobody mapped still is a refusal: it will not resolve on
// a retry, and the person is the one who can get it fixed.
func TestSweep_aConversationNobodyMapped_isARefusalAndNotARetry(t *testing.T) {
	c, parts := consumerWith(t, "<@U07BOT> triagem algo", func(p *consumerParts) {
		p.scopes.err = channel.ErrNoConversation
	})

	if _, err := c.Sweep(t.Context(), -time.Minute, 10); err != nil {
		t.Fatalf("Sweep: %v", err)
	}

	again, err := parts.inbox.Claim(t.Context(), "worker-2", time.Minute, 10)
	if err != nil {
		t.Fatalf("Claim: %v", err)
	}
	if len(again) != 0 {
		t.Error("a refusal that will never resolve was left to be retried forever")
	}
}

/*
An agent that will not start is told; an opener that failed is retried.

Paused, stopped by a switch or still a draft will be just as true next sweep,
so closing the ask and saying so is the answer. Anything else is this side
failing, and answering a good question with a refusal it was never about is
the failure worth avoiding.
*/
func TestSweep_theAgentWillNotStart_isARefusal(t *testing.T) {
	c, parts := consumerWith(t, "<@U07BOT> triagem algo", func(p *consumerParts) {
		p.opener.err = fmt.Errorf("%w: it is paused", channel.ErrWontStart)
	})

	if _, err := c.Sweep(t.Context(), time.Minute, 10); err != nil {
		t.Fatalf("Sweep: %v", err)
	}
	if _, err := c.Answer(t.Context(), time.Minute, 10); err != nil {
		t.Fatalf("Answer: %v", err)
	}
	if len(parts.answers.said) != 1 || !strings.Contains(parts.answers.said[0], "will not start") {
		t.Errorf("said = %v, want the person told", parts.answers.said)
	}
}

func TestSweep_theOpenerFailed_leavesTheAskPending(t *testing.T) {
	c, parts := consumerWith(t, "<@U07BOT> triagem algo", func(p *consumerParts) {
		p.opener.err = errors.New("the ledger is away")
	})

	if _, err := c.Sweep(t.Context(), -time.Minute, 10); err == nil {
		t.Fatal("a failed opener was reported as work done")
	}

	again, _ := parts.inbox.Claim(t.Context(), "worker-2", time.Minute, 10)
	if len(again) != 1 {
		t.Error("an ask was refused because the ledger was away")
	}
}

/*
A store that was away is not an account nobody bound.

Folded together, the refusal would tell somebody their account is not linked —
a sentence they would act on, about a state that was never true. It is the same
class the scope lookup had, one call further down.
*/
func TestSweep_theBindingCouldNotBeRead_leavesTheAskPending(t *testing.T) {
	c, parts := consumerWith(t, "<@U07BOT> triagem algo", func(p *consumerParts) {
		p.bindErr = errors.New("the settings store is away")
	})

	if _, err := c.Sweep(t.Context(), -time.Minute, 10); err == nil {
		t.Fatal("a failure was reported as work done")
	}
	if len(parts.answers.said) != 0 {
		t.Errorf("said = %v, want nothing said about our own failure", parts.answers.said)
	}

	again, _ := parts.inbox.Claim(t.Context(), "worker-2", time.Minute, 10)
	if len(again) != 1 {
		t.Error("the ask was closed because the settings store was away")
	}
}

/*
A mention in a room that only reports starts nothing, and reads no catalogue.

The catalogue assertion is the load-bearing half. Nothing would come of such a
mention today anyway — no agent can be published at the installation and the
catalogue compares the company for equality — but both of those live in another
package and neither says why. Proving the refusal happens without reading the
catalogue at all is what pins the rule here, where it is stated, rather than to
a SQL predicate that has every reason to change.
*/
func TestSweep_aMentionInARoomThatOnlyReports_startsNothingWithoutReadingTheCatalogue(t *testing.T) {
	c, parts := consumerWith(t, "<@U07BOT> triagem esse chamado", func(p *consumerParts) {
		p.scopes.err = fmt.Errorf("%w: acme-slack/C07-ops", channel.ErrAnnouncesOnly)
		p.publishedErr = errors.New("the registry is away")
	})

	if _, err := c.Sweep(t.Context(), time.Minute, 10); err != nil {
		t.Fatalf("Sweep: %v", err)
	}
	if parts.opener.calls != 0 {
		t.Fatal("a run opened from a room that only reports")
	}
	if parts.listCalls != 0 {
		t.Errorf("read the catalogue %d times, want the refusal to need none", parts.listCalls)
	}
	if _, err := c.Answer(t.Context(), time.Minute, 10); err != nil {
		t.Fatalf("Answer: %v", err)
	}
	if len(parts.answers.said) != 1 || !strings.Contains(parts.answers.said[0], "only reports") {
		t.Fatalf("said = %v, want the person told what the room is for", parts.answers.said)
	}
}
