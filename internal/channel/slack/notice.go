package slack

import (
	"fmt"
	"strings"

	"github.com/fuseone/agents/internal/channel"
)

// maxNoticeSection is Slack's own limit for a section's text, in characters.
const maxNoticeSection = 3000

/*
noticePost is an agent's notice as one message (NT-022).

The header is the platform's: which agent wrote this and where its run is. The
words follow as a quote, escaped, so nothing in them acts as markup, and the
only calls are {{mention:ID}} markers for people the room lists as it is
configured now. Previews stay off and Slack parses nothing, so a link the model
chose is shown and never fetched. The fallback a phone shows is the header
alone: the words reach a reader only through the protections above.
*/
func noticePost(c channel.Conversation, m channel.Message) postMessage {
	no := false
	header := "Notice from agent *" + escape(string(m.Agent)) + "*"
	link := fmt.Sprintf(" · invocation: %s", m.RunID)
	if m.Link != "" {
		link = fmt.Sprintf(" · <%s|invocation: %s>", m.Link, m.RunID)
	}
	blocks := []any{context_(header + link)}
	for _, section := range noticeSections(m.NoticeText, c.AllowedMentions) {
		blocks = append(blocks, answerSection(section))
	}
	return postMessage{
		Channel: c.ID, Text: "Notice from agent " + escape(string(m.Agent)),
		Blocks: blocks, Parse: "none", UnfurlLinks: &no, UnfurlMedia: &no,
	}
}

// noticeSections quotes every line of the words and packs the lines into
// sections Slack accepts. Calls are decided over the whole text first, so a
// person is called once however the text is cut.
func noticeSections(text string, allowed []channel.AllowedMention) []string {
	text, kept := keepCalls(text, allowed)
	var sections []string
	var current []rune
	for _, line := range strings.Split(text, "\n") {
		quoted := ">"
		if line != "" {
			quoted += " " + escape(line)
		}
		for _, piece := range cutLine([]rune(kept.say(quoted)), maxNoticeSection) {
			switch {
			case len(current) == 0:
				current = piece
			case len(current)+1+len(piece) <= maxNoticeSection:
				current = append(append(current, '\n'), piece...)
			default:
				sections = append(sections, string(current))
				current = piece
			}
		}
	}
	return append(sections, string(current))
}

/*
cutLine splits one quoted line into pieces of at most limit characters, each
still a quote. A cut never falls inside an escape or a call: either half of
`&amp;` or `<@U…>` would be shown as text the agent never wrote, or worse, as
a call nobody listed.
*/
func cutLine(line []rune, limit int) [][]rune {
	var pieces [][]rune
	for len(line) > limit {
		at := safeCut(line, limit)
		pieces = append(pieces, line[:at])
		line = append([]rune("> "), line[at:]...)
	}
	return append(pieces, line)
}

// safeCut is the last position at or before limit that is outside a token.
func safeCut(line []rune, limit int) int {
	safe, inside := 0, false
	for i := 0; i <= limit && i < len(line); i++ {
		if !inside {
			safe = i
		}
		switch line[i] {
		case '&', '<':
			inside = true
		case ';', '>':
			inside = false
		}
	}
	if safe <= 2 {
		return limit
	}
	return safe
}
