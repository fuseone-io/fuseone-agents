package slack

import (
	"fmt"
	"strings"

	"github.com/fuseone/agents/internal/channel"
)

// namedTools bounds the list. A server can redefine hundreds at once, and
// Slack refuses a section past three thousand characters: the notice about the
// largest change would be the one that never arrives.
const namedTools = 10

// toolsChanged says what happened and what it costs. Both, because "the
// definition changed" alone reads as trivia while agents are being refused.
//
// Server and tool names come from outside the platform, so they are escaped: a
// tool named as a broadcast must not become one.
func toolsChanged(m channel.Message) string {
	if len(m.Tools) == 1 {
		return fmt.Sprintf("%s changed a tool after it was classified. Calls to it are refused until somebody reviews the change.",
			escape(m.Server))
	}
	return fmt.Sprintf("%s changed %d tools after they were classified. Calls to them are refused until somebody reviews the change.",
		escape(m.Server), len(m.Tools))
}

func toolsChangedDetail(m channel.Message) []any {
	shown := m.Tools[:min(len(m.Tools), namedTools)]
	lines := make([]string, 0, len(shown)+1)
	for _, tool := range shown {
		name := []rune(tool)
		lines = append(lines, "`"+escape(string(name[:min(len(name), 128)]))+"`")
	}
	if rest := len(m.Tools) - len(shown); rest > 0 {
		lines = append(lines, fmt.Sprintf("and %d more", rest))
	}
	out := []any{section(strings.Join(lines, "\n"))}
	if m.Link != "" {
		out = append(out, context_(fmt.Sprintf("<%s|Review the tools>", m.Link)))
	}
	return out
}
