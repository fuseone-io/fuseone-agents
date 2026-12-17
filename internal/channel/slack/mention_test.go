package slack

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/fuseone/agents/internal/channel"
)

var csirtAndAna = []channel.AllowedMention{{ID: "S0123ABCDEF", Label: "csirt"}, {ID: "U07ANA001"}}

const csirtMarker, anaMarker = "{{mention:S0123ABCDEF}}", "{{mention:U07ANA001}}"

// A marker for somebody on the list becomes Slack's form.
func TestAnswerText_aMarkerForSomebodyListed_callsThem(t *testing.T) {
	t.Parallel()
	for name, one := range map[string]struct{ said, want string }{
		"a group":                       {"veja " + csirtMarker, "veja <!subteam^S0123ABCDEF>"},
		"a person":                      {"veja " + anaMarker + ", por favor", "veja <@U07ANA001>, por favor"},
		"inside bold":                   {"**" + csirtMarker + "**", "*<!subteam^S0123ABCDEF>*"},
		"in a heading":                  {"## Aviso " + anaMarker, "*Aviso <@U07ANA001>*"},
		"in a list":                     {"- " + anaMarker, "- <@U07ANA001>"},
		"beside code":                   {"`a` " + anaMarker + " ``b``", "`a` <@U07ANA001> ``b``"},
		"after a fence":                 {"```\na\n```\n" + anaMarker, "```\na\n```\n<@U07ANA001>"},
		"after a quote and a blank one": {"> a\n\n" + anaMarker, "&gt; a\n\n<@U07ANA001>"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if got := answerText(one.said, csirtAndAna); got != one.want {
				t.Errorf("answerText(%q) = %q, want %q", one.said, got, one.want)
			}
		})
	}
}

// Slack's own forms are what an agent copies from somebody else's text. They
// are shown as characters even when they name somebody on the list.
func TestAnswerText_slacksOwnForms_neverAct(t *testing.T) {
	t.Parallel()
	for _, said := range []string{
		"<!subteam^S0123ABCDEF>", "<!subteam^S0123ABCDEF|csirt>", "<@U07ANA001>", "<@U07ANA001|ana>",
		"<!channel>", "<!here>", "<!everyone>", "<!here|S0123ABCDEF>", "<https://evil.example|S0123ABCDEF>",
	} {
		if got := answerText(said, csirtAndAna); strings.ContainsAny(got, "<>") {
			t.Errorf("answerText(%q) = %q, want it escaped", said, got)
		}
	}
}

// What is not a call stays the marker it is.
func TestAnswerText_aMarkerThatMayNotCall_isShownAsWritten(t *testing.T) {
	t.Parallel()
	for name, said := range map[string]string{
		"a group nobody listed":         "{{mention:S0OTHER001}}",
		"the whole channel":             "{{mention:channel}} {{mention:here}} {{mention:everyone}}",
		"the whole channel, in capital": "{{mention:CHANNEL}} {{mention:HERE}} {{mention:EVERYONE}}",
		"cut before its end":            "{{mention:U07ANA001",
		"inline code":                   "`" + anaMarker + "`",
		"inline code, two backticks":    "`` " + anaMarker + " ``",
		"two backticks around one":      "`` a ` " + anaMarker + " ``",
		"code across two lines":         "`a\n" + anaMarker + "`",
		"code that never closes":        "`a " + anaMarker,
		"a fence":                       "```\n" + anaMarker + "\n```",
		"a fence that never closes":     "```\na\n\n" + anaMarker,
		"a fence of tildes":             "~~~\n" + anaMarker + "\n~~~",
		"a fence in a list":             "- ~~~\n  " + anaMarker + "\n  ~~~",
		"an indented block":             "a:\n\n    " + anaMarker,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if got := answerText(said, csirtAndAna); got != said {
				t.Errorf("answerText(%q) = %q, want it as written", said, got)
			}
		})
	}
	for name, said := range map[string]string{
		"a quote":                       "> " + anaMarker,
		"a quote with no space":         ">" + anaMarker,
		"a quote in a list":             "- > " + anaMarker,
		"a quote's next line":           "> alguém escreveu\n" + anaMarker,
		"after Slack's quote of it all": ">>> alguém escreveu\n\n" + anaMarker,
		"where Slack still draws code":  "```\na\n```js\n```\n" + anaMarker,
		"a fence inside a longer fence": "````\n```\n" + anaMarker + "\n```\n````",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if got := answerText(said, csirtAndAna); strings.Contains(got, "<") || !strings.Contains(got, anaMarker) {
				t.Errorf("answerText(%q) = %q, want the marker as written", said, got)
			}
		})
	}
}

func TestAnswerText_withNoList_mentionsNobody(t *testing.T) {
	t.Parallel()
	if got := answerText(csirtMarker, nil); got != csirtMarker {
		t.Errorf("answerText = %q, want it shown and not acted on", got)
	}
}

// One message calls each person or group once; after that it says the name.
func TestAnswerText_theSameMarkerTwice_callsOnce(t *testing.T) {
	t.Parallel()
	got := answerText(csirtMarker+" e "+csirtMarker+"\n"+anaMarker+" e "+anaMarker, csirtAndAna)
	if want := "<!subteam^S0123ABCDEF> e @csirt\n<@U07ANA001> e @U07ANA001"; got != want {
		t.Errorf("answerText = %q, want %q", got, want)
	}
}

// One quoted before does not use up the call that was meant.
func TestAnswerText_quotedThenMeant_callsTheOneThatWasMeant(t *testing.T) {
	t.Parallel()
	got := answerText("> "+anaMarker+"\n\n"+anaMarker, csirtAndAna)
	if want := "&gt; " + anaMarker + "\n\n<@U07ANA001>"; got != want {
		t.Errorf("answerText = %q, want %q", got, want)
	}
}

// A label is typed by a person, and shown: it must not become markup.
func TestAnswerText_aLabelWithMarkup_isShownLiteral(t *testing.T) {
	t.Parallel()
	got := answerText(anaMarker+" "+anaMarker, []channel.AllowedMention{{ID: "U07ANA001", Label: "<!channel>"}})
	if strings.Contains(got, "<!channel>") {
		t.Errorf("answerText = %q: the label became a broadcast", got)
	}
}

// The placeholder is this package's own: an answer that writes one gets no
// call out of it.
func TestAnswerText_aForgedPlaceholder_callsNobodyExtra(t *testing.T) {
	t.Parallel()
	got := answerText("`\x000\x00` "+anaMarker, csirtAndAna)
	if want := "`0` <@U07ANA001>"; got != want {
		t.Errorf("answerText = %q, want %q", got, want)
	}
}

// Slack must not go looking for names or links in the model's text by itself.
func TestAnswerBlocks_theModelsText_isVerbatim(t *testing.T) {
	t.Parallel()
	for _, formatted := range []bool{false, true} {
		encoded, err := json.Marshal(answerBlocksFor(channel.Conversation{FormattedAnswers: formatted},
			channel.Message{Answer: "um @here\n\ndois"})[0])
		if err != nil || !strings.Contains(string(encoded), `"verbatim":true`) {
			t.Errorf("formatted %v: block = %s, %v; want it verbatim", formatted, encoded, err)
		}
	}
}

// posted is what Slack receives for an answer announced in a conversation.
func posted(t *testing.T, at channel.Conversation, answer string) string {
	t.Helper()
	var body []byte
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ = io.ReadAll(r.Body)
		_, _ = io.WriteString(w, `{"ok":true,"ts":"1.1"}`)
	}))
	defer server.Close()
	if _, err := New("xoxb-test").WithEndpointBase(server.URL).PostPlaced(t.Context(), at, channel.Message{
		Event: channel.EventFinished, RunID: "run-1", Agent: "triage", Answer: answer,
	}); err != nil {
		t.Fatalf("PostPlaced: %v", err)
	}
	var sent any
	if err := json.Unmarshal(body, &sent); err != nil {
		t.Fatalf("decode: %v", err)
	}
	var texts []string
	var walk func(any)
	walk = func(v any) {
		switch v := v.(type) {
		case map[string]any:
			if text, ok := v["text"].(string); ok {
				texts = append(texts, text)
			}
			for _, inner := range v {
				walk(inner)
			}
		case []any:
			for _, inner := range v {
				walk(inner)
			}
		}
	}
	walk(sent)
	return strings.Join(texts, "\n")
}

// Rendered as blocks or as one, the message calls the group exactly once.
func TestPostPlaced_anAllowedMention_callsOnceHoweverItIsRendered(t *testing.T) {
	t.Parallel()
	for name, answer := range map[string]string{
		"short": "para " + csirtMarker + "\n\nrepito " + csirtMarker,
		// A paragraph past the section limit falls back to the single block.
		"too long for sections": "para " + csirtMarker + "\n\n" + strings.Repeat("a", maxSectionChars+1),
	} {
		for _, formatted := range []bool{false, true} {
			got := posted(t, channel.Conversation{
				ID: "C07", FormattedAnswers: formatted, AllowedMentions: csirtAndAna,
			}, answer)
			if n := strings.Count(got, "<!subteam^S0123ABCDEF>"); n != 1 {
				t.Errorf("%s, formatted %v: called %d times, want 1", name, formatted, n)
			}
		}
	}
}
