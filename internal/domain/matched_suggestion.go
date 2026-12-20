package domain

// SuggestionSource names a suggestion a ruling coincided with (NT-024). An
// enumeration, never free text: a ruling is an immutable record, and a source
// is a reference.
type SuggestionSource string

const (
	// SuggestionKnown is the shipped catalogue the platform reviews.
	SuggestionKnown SuggestionSource = "known"
	// SuggestionServerHints is the tool's own server's word about itself.
	SuggestionServerHints SuggestionSource = "server_hints"
)
