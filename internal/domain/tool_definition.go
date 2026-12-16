package domain

import (
	"encoding/json"
	"time"
)

// ToolDefinition is one tool as its server described it at some point: what a
// Curator reads before ruling, and what the ruling's digest names.
type ToolDefinition struct {
	Digest      string
	Tool        ToolID
	Description string
	// InputSchema is the whole schema the server sent, not the properties the
	// model is handed: the envelope is part of what was judged.
	InputSchema json.RawMessage
	FirstSeenAt time.Time
}
