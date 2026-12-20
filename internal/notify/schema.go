package notify

import "github.com/fuseone/agents/internal/domain"

const toolDescription = "Post a short plain-text notice to one of the rooms this run may notify, named exactly as listed. The platform adds a header naming the agent and the run. The notice is queued: posting follows shortly and can still fail."

func toolSchema() map[string]any {
	return map[string]any{
		"destination": map[string]any{
			"type": "string", "description": "One of the room names this run lists for notices, copied exactly.",
		},
		"text": map[string]any{
			"type": "string", "minLength": 1, "maxLength": MaxText,
			"description": "Plain text, at most 3,000 characters. Newlines are allowed; markup is shown as written. Never include secrets.",
		},
	}
}

// ToolEntry is how the console lists the notice beside every other tool.
func ToolEntry() domain.ToolEntry {
	return domain.ToolEntry{
		ID: domain.ToolNotify, Server: "fuseone:notify",
		Description: toolDescription,
		Effect:      domain.EffectWrite,
		Native:      true,
		Scope:       domain.Scope{Company: domain.Installation},
		OnSurface:   true,
	}
}
