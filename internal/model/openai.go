package model

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/fuseone/agents/internal/domain"
	"github.com/fuseone/agents/internal/engine"
)

// OpenAICompatible speaks the chat-completions wire format.
//
// One implementation covers most of the market — OpenAI, DeepSeek, Kimi,
// Groq, xAI, Together, Mistral, and anything self-hosted behind vLLM or
// Ollama — because they all expose the same endpoint shape and differ only in
// base URL, model identifier, and which optional fields they honour.
//
// The client is hand-written rather than taken from a vendor SDK for exactly
// that reason: the differences that matter here are in the *edges* each
// provider gets wrong (usage accounting, reasoning controls, argument
// encoding), and a vendor SDK bakes in one provider's assumptions about them.
type OpenAICompatible struct {
	http     *http.Client
	provider Provider
	cfg      Config
	tools    ToolSchemas
}

func NewOpenAICompatible(provider Provider, cfg Config, tools ToolSchemas, hc *http.Client) *OpenAICompatible {
	cfg.withDefaults()
	if hc == nil {
		hc = &http.Client{Timeout: 10 * time.Minute}
	}
	return &OpenAICompatible{http: hc, provider: provider, cfg: cfg, tools: tools}
}

var _ engine.Planner = (*OpenAICompatible)(nil)

func (o *OpenAICompatible) Plan(ctx context.Context, in engine.PlanInput) (engine.Proposal, error) {
	// Built once for this request and used in both directions: the names the
	// provider is offered, and the identifier a proposal is read back as.
	offered := namesFor(in)
	guidance := prefixStablePlanningNote(in, o.cfg.ReplyLocale, o.tools, offered)
	// This path has no volatile slot, so the note rides with the guidance;
	// the cache it invalidates when the set changes is the automatic one.
	for _, note := range []string{unavailableToolsNote(in), awaitingRulingNote(in)} {
		if note != "" {
			guidance += "\n\n" + note
		}
	}
	prompt := promptInputBreakdown(in, o.cfg, o.tools, offered, guidance)
	chatTools, err := o.chatTools(in, offered)
	if err != nil {
		return engine.Proposal{}, err
	}
	body := chatRequest{
		// Not overridable here, unlike the Anthropic path: this client sends
		// the planner's model and nothing reads in.Model, so cfg.Model is the
		// effective one and every figure below belongs to it.
		Model:     o.cfg.Model,
		Messages:  o.chatMessages(in, offered, guidance),
		Tools:     chatTools,
		MaxTokens: o.cfg.MaxTokens,
	}
	// Only some providers accept a reasoning control, and an unknown field is
	// a 400 on the strict ones — send it only where it is supported.
	if o.provider.SupportsReasoningEffort {
		body.ReasoningEffort = o.cfg.Effort
	}
	// Same discipline for the cache key: it steers cache routing and
	// accounting per agent where the provider takes it, and is a 400 where
	// it does not.
	if o.provider.SupportsPromptCacheKey {
		body.PromptCacheKey = o.cfg.CacheKey
	}
	prompt.Digests = openAIPrefixDigests(body)

	var out chatResponse
	if err := o.post(ctx, "/chat/completions", body, &out); err != nil {
		return engine.Proposal{}, err
	}
	if len(out.Choices) == 0 {
		return engine.Proposal{}, fmt.Errorf("model: %s returned no choices", o.provider.Name)
	}

	choice := out.Choices[0]
	// Providers spell a policy stop differently; treat them all as a refusal
	// so the caller has one condition to handle across every provider.
	use := resolveModelUse(o.cfg, o.cfg.Model, out.Model)
	cost := o.costAt(out.Usage, use.Price)
	price := priceUse(use.Price, use.Configured, cost)
	if choice.FinishReason == "content_filter" {
		// Billed, as on every provider: a proposal returned beside an error is
		// dropped by the runner, so the spend travels as the failure's own
		// (#132).
		return engine.Proposal{}, &engine.SpentPlanError{
			Cost: cost, Prompt: prompt, Price: price, Provider: o.provider.Name,
			Model: o.cfg.Model, ServedModel: use.Divergence,
			Err: providerRefused(o.provider.Name),
		}
	}

	return o.proposalFrom(choice, offered, prompt, cost, price, use.Divergence), nil
}

func (o *OpenAICompatible) proposalFrom(
	c chatChoice, offered names, prompt domain.PromptInputBreakdown,
	cost domain.Cost, price domain.ModelPriceUse, servedModel string,
) engine.Proposal {
	p := engine.Proposal{
		Cost: cost, Prompt: prompt, Price: price, Provider: o.provider.Name,
		Model: o.cfg.Model, ServedModel: servedModel,
	}

	if len(c.Message.ToolCalls) > 0 {
		call := c.Message.ToolCalls[0]
		tool := offered.idOf(call.Function.Name)
		if isFinishTool(tool) {
			return finishProposal([]byte(call.Function.Arguments), p, c.Message.Content, len(c.Message.ToolCalls))
		}
		p.Tool = tool
		// Arguments arrive as a JSON *string* here, unlike Anthropic's object.
		// The Gate validates the decoded form, so pass the bytes through.
		p.Args = []byte(call.Function.Arguments)
		return p
	}

	p.Outcome = strings.TrimSpace(c.Message.Content)
	return p
}

// cost converts usage, honouring whichever cache accounting the provider
// happens to report.
//
// This is where multi-provider support genuinely degrades: OpenAI reports
// cached tokens under prompt_tokens_details, DeepSeek under its own
// hit/miss pair, and most others report nothing at all. On a provider that
// reports nothing, cached tokens are billed as ordinary input — the figure is
// an over-estimate, never a silent under-count.
func (o *OpenAICompatible) costAt(u chatUsage, pr Prices) domain.Cost {
	const perMillion = 1_000_000

	cached := u.PromptTokensDetails.CachedTokens
	if cached == 0 {
		cached = u.PromptCacheHitTokens
	}
	uncached := u.PromptTokens - cached
	if uncached < 0 {
		uncached = u.PromptTokens
		cached = 0
	}

	micros := uncached*pr.InputMicros/perMillion +
		u.CompletionTokens*pr.OutputMicros/perMillion +
		cached*pr.CacheReadMicros/perMillion

	return domain.Cost{
		InputTokens:     uncached,
		OutputTokens:    u.CompletionTokens,
		CacheReadTokens: cached,
		Micros:          micros,
	}
}

func (o *OpenAICompatible) chatMessages(
	in engine.PlanInput, offered names, guidance string,
) []chatMessage {
	// OpenAI-compatible endpoints do not share an explicit cache-breakpoint
	// field. Keep per-stage guidance stable so normal transcript growth preserves
	// an exact prefix without sending a field that stricter compatible endpoints
	// reject. Crossing the transcript budget compacts a completed result
	// generation at once; that deliberately starts a new bounded prefix, then
	// leaves it stable until the next generation crosses.
	system := o.cfg.SystemPrompt + "\n\n" + loopContract
	if guidance != "" {
		system += "\n\n" + guidance
	}
	msgs := []chatMessage{{Role: "system", Content: system}}

	for _, t := range in.Transcript {
		switch t.Kind {
		case engine.TurnInput, engine.TurnNote:
			msgs = append(msgs, chatMessage{Role: "user", Content: t.Text})

		case engine.TurnToolUse:
			msgs = append(msgs, chatMessage{
				Role: "assistant",
				ToolCalls: []chatToolCall{{
					ID:       t.CallID,
					Type:     "function",
					Function: chatFunctionCall{Name: offered.wire[t.Tool], Arguments: argsString(t.Args)},
				}},
			})

		case engine.TurnToolResult:
			msgs = append(msgs, chatMessage{Role: "tool", ToolCallID: t.CallID, Content: toolResultContent(t)})
		}
	}

	if len(msgs) == 1 {
		msgs = append(msgs, chatMessage{Role: "user", Content: nothingSaid})
	}
	return msgs
}

func (o *OpenAICompatible) chatTools(in engine.PlanInput, offered names) ([]chatTool, error) {
	declared := declaredUnavailable(in)
	out := make([]chatTool, 0, len(in.Tools))
	for _, id := range describedTools(in) {
		if isContextReadTool(id) {
			out = append(out, contextReadChatTool(offered))
			continue
		}
		if o.tools == nil {
			// A rig with no schema view at all; production always has one.
			continue
		}
		_, desc, schema, ok := o.tools.Schema(id)
		if err := staleDeclaration(id, declared[id], ok); err != nil {
			return nil, err
		}
		if !ok {
			// Declared by the engine and still absent: planned around.
			continue
		}
		out = append(out, chatTool{
			Type: "function",
			Function: chatFunctionDef{
				Name:        offered.wire[id],
				Description: desc,
				// The fields, whatever shape their author wrote. A schema
				// written as the whole object would otherwise become a
				// property called "type" and one called "properties", and the
				// provider refuses the request for a schema that is invalid
				// without saying which tool wrote it.
				Parameters: objectSchema(schema),
			},
		})
	}
	out = append(out, chatTool{
		Type: "function",
		Function: chatFunctionDef{
			Name:        offered.wire[finishToolID],
			Description: finishToolDescription,
			Parameters: map[string]any{
				"type":       "object",
				"properties": finishToolSchema(),
			},
		},
	})
	return out, nil
}

func contextReadChatTool(offered names) chatTool {
	return chatTool{
		Type: "function",
		Function: chatFunctionDef{
			Name:        offered.wire[domain.ToolContextRead],
			Description: contextReadToolDescription,
			Parameters: map[string]any{
				"type":       "object",
				"properties": contextReadToolSchema(),
			},
		},
	}
}

func (o *OpenAICompatible) post(ctx context.Context, path string, body, into any) error {
	payload, err := json.Marshal(body)
	if err != nil {
		return fmt.Errorf("model: encode request: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		strings.TrimSuffix(o.provider.BaseURL, "/")+path, bytes.NewReader(payload))
	if err != nil {
		return fmt.Errorf("model: build request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	if o.provider.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+o.provider.APIKey)
	}
	for k, v := range o.provider.Headers {
		req.Header.Set(k, v)
	}

	resp, err := o.http.Do(req)
	if err != nil {
		return networkFailure(o.provider.Name, err)
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if err != nil {
		return fmt.Errorf("model: read response: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		// The body carries the provider's own error text, which is the only
		// thing that makes a 400 from an unfamiliar provider diagnosable.
		return openAIHTTPFailure(o.provider.Name, resp.StatusCode, requestIDFrom(resp.Header), string(raw))
	}
	if err := json.Unmarshal(raw, into); err != nil {
		return fmt.Errorf("model: decode %s response: %w", o.provider.Name, err)
	}
	return nil
}

func argsString(args []byte) string {
	if len(args) == 0 {
		return "{}"
	}
	return string(args)
}

// --- wire format -------------------------------------------------------------

type chatRequest struct {
	Model           string        `json:"model"`
	Messages        []chatMessage `json:"messages"`
	Tools           []chatTool    `json:"tools,omitempty"`
	MaxTokens       int64         `json:"max_tokens,omitempty"`
	ReasoningEffort string        `json:"reasoning_effort,omitempty"`
	PromptCacheKey  string        `json:"prompt_cache_key,omitempty"`
}

type chatMessage struct {
	Role       string         `json:"role"`
	Content    string         `json:"content,omitempty"`
	ToolCalls  []chatToolCall `json:"tool_calls,omitempty"`
	ToolCallID string         `json:"tool_call_id,omitempty"`
}

type chatToolCall struct {
	ID       string           `json:"id"`
	Type     string           `json:"type"`
	Function chatFunctionCall `json:"function"`
}

type chatFunctionCall struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

type chatTool struct {
	Type     string          `json:"type"`
	Function chatFunctionDef `json:"function"`
}

type chatFunctionDef struct {
	Name        string         `json:"name"`
	Description string         `json:"description,omitempty"`
	Parameters  map[string]any `json:"parameters"`
}

type chatResponse struct {
	Choices []chatChoice `json:"choices"`
	Usage   chatUsage    `json:"usage"`
	Model   string       `json:"model"`
}

type chatChoice struct {
	FinishReason string      `json:"finish_reason"`
	Message      chatMessage `json:"message"`
}

// chatUsage carries every cache-accounting shape seen in the wild; whichever
// the provider populates is the one that gets used.
type chatUsage struct {
	PromptTokens        int64 `json:"prompt_tokens"`
	CompletionTokens    int64 `json:"completion_tokens"`
	PromptTokensDetails struct {
		CachedTokens int64 `json:"cached_tokens"`
	} `json:"prompt_tokens_details"`
	PromptCacheHitTokens int64 `json:"prompt_cache_hit_tokens"`
}
