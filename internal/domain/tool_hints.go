package domain

/*
ToolHints are what an MCP server says about its own tool (NT-024): the two
annotations a classification suggestion is drawn from. They are the server's
word, never a ruling — a server can call a tool that deletes data read-only —
so they only ever suggest, a person decides, and they are not part of the
definition a ruling judges.

The zero value states nothing. The SDK carries readOnlyHint as a plain bool,
so a tool with no annotations, with `annotations: {}`, with a title alone and
with `readOnlyHint: false` all arrive here alike; destructiveHint is a
pointer, so its absence survives.
*/
type ToolHints struct {
	ReadOnly    bool
	Destructive *bool
}

// ToolHint names the stated hint a suggestion came from, so the console can
// say in the server's own terms what it claimed.
type ToolHint string

const (
	HintReadOnly       ToolHint = "readOnly"
	HintDestructive    ToolHint = "destructive"
	HintNotDestructive ToolHint = "notDestructive"
)

// Suggest is the effect the hints point to, and the hint that points there.
// Nothing stated suggests nothing, though the protocol's defaults would read
// it as possibly destructive: that reading would turn every tool with an
// empty annotations object into a destructive suggestion. Never financial —
// no hint says a tool moves money.
func (h ToolHints) Suggest() (Effect, ToolHint, bool) {
	switch {
	case h.ReadOnly:
		// The protocol reads destructiveHint only for a tool that is not
		// read-only.
		return EffectRead, HintReadOnly, true
	case h.Destructive == nil:
		return EffectUnknown, "", false
	case *h.Destructive:
		return EffectDestructive, HintDestructive, true
	default:
		return EffectWrite, HintNotDestructive, true
	}
}
