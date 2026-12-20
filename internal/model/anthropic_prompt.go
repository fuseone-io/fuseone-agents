package model

import (
	"encoding/json"
	"strings"

	"github.com/anthropics/anthropic-sdk-go"

	"github.com/fuseone/agents/internal/engine"
)

// system carries two breakpoints. The first covers tools, instructions and the
// loop contract, which change only with the definition. The second covers the
// guidance, which names the step: an agent whose steps are one query each
// changes it on most turns, and behind a single breakpoint every step change
// re-wrote the whole instructions to cache. Only Anthropic's changing
// remaining budget stays outside both.
func (a *Anthropic) system(guidance string) []anthropic.TextBlockParam {
	blocks := []anthropic.TextBlockParam{{Text: a.cfg.SystemPrompt}, {Text: loopContract}}
	blocks[1].CacheControl = a.prefixCacheControl()
	if guidance != "" {
		blocks = append(blocks, anthropic.TextBlockParam{
			Text: guidance, CacheControl: a.prefixCacheControl(),
		})
	}
	return blocks
}

// prefixCacheControl is the one place the longer window applies. The ordering
// rule — longer TTLs before shorter — holds by construction: this breakpoint
// precedes the message tail, which keeps the default.
func (a *Anthropic) prefixCacheControl() anthropic.CacheControlEphemeralParam {
	cache := anthropic.NewCacheControlEphemeralParam()
	if a.cfg.CachePrefixTTL == "1h" {
		cache.TTL = anthropic.CacheControlEphemeralTTLTTL1h
	}
	return cache
}

// messages caches the ledger prefix and places changing guidance after it.
func (a *Anthropic) messages(
	in engine.PlanInput, offered names, guidance string,
) []anthropic.MessageParam {
	messages := messagesFrom(in.Transcript, offered)
	cacheMessageTail(messages)
	if guidance != "" {
		block := anthropic.NewTextBlock(guidance)
		if len(messages) > 0 && messages[len(messages)-1].Role == anthropic.MessageParamRoleUser {
			messages[len(messages)-1].Content = append(messages[len(messages)-1].Content, block)
		} else {
			messages = append(messages, anthropic.NewUserMessage(block))
		}
	}
	return messages
}

func volatilePlanningNote(in engine.PlanInput) string {
	notes := make([]string, 0, 3)
	for _, note := range []string{budgetNote(in), unavailableToolsNote(in), awaitingRulingNote(in)} {
		if note != "" {
			notes = append(notes, note)
		}
	}
	return strings.Join(notes, "\n\n")
}

func cacheMessageTail(messages []anthropic.MessageParam) {
	if len(messages) == 0 || len(messages[len(messages)-1].Content) == 0 {
		return
	}
	content := messages[len(messages)-1].Content
	cache := anthropic.NewCacheControlEphemeralParam()
	block := &content[len(content)-1]
	switch {
	case block.OfText != nil:
		block.OfText.CacheControl = cache
	case block.OfToolUse != nil:
		block.OfToolUse.CacheControl = cache
	case block.OfToolResult != nil:
		block.OfToolResult.CacheControl = cache
	}
}

// messagesFrom rebuilds provider messages from the ledger-derived transcript.
func messagesFrom(turns []engine.Turn, offered names) []anthropic.MessageParam {
	var out []anthropic.MessageParam
	for _, turn := range turns {
		out = appendAnthropicTurn(out, turn, offered)
	}
	if len(out) == 0 {
		out = append(out, anthropic.NewUserMessage(anthropic.NewTextBlock(nothingSaid)))
	}
	return out
}

func appendAnthropicTurn(
	out []anthropic.MessageParam, turn engine.Turn, offered names,
) []anthropic.MessageParam {
	switch turn.Kind {
	case engine.TurnInput, engine.TurnNote:
		return append(out, anthropic.NewUserMessage(anthropic.NewTextBlock(turn.Text)))
	case engine.TurnToolUse:
		var input any // Tool arguments are arbitrary JSON values on the provider wire.
		if len(turn.Args) > 0 {
			_ = json.Unmarshal(turn.Args, &input)
		}
		return append(out, anthropic.NewAssistantMessage(
			anthropic.NewToolUseBlock(turn.CallID, input, offered.wire[turn.Tool])))
	case engine.TurnToolResult:
		return append(out, anthropic.NewUserMessage(
			anthropic.NewToolResultBlock(turn.CallID, toolResultContent(turn), turn.Failed)))
	}
	return out
}
