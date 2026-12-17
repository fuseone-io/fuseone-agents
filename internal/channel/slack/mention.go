package slack

import (
	"regexp"
	"strconv"
	"strings"

	"github.com/fuseone/agents/internal/channel"
)

/*
Calling somebody, and why an agent does not write Slack's own form for it.

`<@U…>` and `<!subteam^S…>` are what an agent copies when it quotes a message,
an alert or a log. They are always shown as characters. An agent that means to
call somebody writes `{{mention:ID}}`, and only this file turns that into
Slack's form: for somebody the conversation lists, outside code and quotes,
and once for each message.
*/
var mentionMarker = regexp.MustCompile(`\{\{mention:([A-Z0-9]+)\}\}`)

// calls holds what each place kept in a text says, while the text around it is
// translated and escaped.
type calls []string

// keepCalls puts a placeholder where a marker calls or names somebody. It
// reads the whole message at once: what is code or a quote is decided by lines
// other than the marker's own.
func keepCalls(text string, allowed []channel.AllowedMention) (string, calls) {
	// NUL delimits a placeholder, so none may come from the text.
	text = strings.ReplaceAll(strings.ReplaceAll(text, "\x00", ""), "\r\n", "\n")
	listed := make(map[string]channel.AllowedMention, len(allowed))
	for _, one := range allowed {
		listed[one.ID] = one
	}
	var kept calls
	called := map[string]bool{}
	return replaceProse(text, mentionMarker, func(marker string) string {
		one, ok := listed[mentionMarker.FindStringSubmatch(marker)[1]]
		if !ok {
			return marker
		}
		kept = append(kept, mentionOf(one, called[one.ID]))
		called[one.ID] = true
		return placeholder(len(kept) - 1)
	}), kept
}

// say writes each call in its place, after everything else was escaped.
func (c calls) say(rendered string) string {
	for i, written := range c {
		rendered = strings.Replace(rendered, placeholder(i), written, 1)
	}
	return rendered
}

func placeholder(i int) string { return "\x00" + strconv.Itoa(i) + "\x00" }

// mentionOf is Slack's form the first time, and the name alone after that.
func mentionOf(one channel.AllowedMention, again bool) string {
	switch {
	case again && one.Label != "":
		return "@" + strings.ReplaceAll(escape(one.Label), "\x00", "")
	case again:
		return "@" + one.ID
	case one.Group():
		return "<!subteam^" + one.ID + ">"
	}
	return "<@" + one.ID + ">"
}

// answerText is a whole answer as one Slack text.
func answerText(text string, allowed []channel.AllowedMention) string {
	text, kept := keepCalls(text, allowed)
	return kept.say(outcome(text))
}
