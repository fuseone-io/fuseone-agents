package admin

import "github.com/fuseone/agents/internal/domain"

// storedHints is a server's word about its tool as the published row keeps it
// (NT-024). Absent when the server stated nothing, which is also how a row an
// older worker wrote reads: no suggestion rather than a decoding failure.
type storedHints struct {
	ReadOnly    bool  `json:"readOnly,omitempty"`
	Destructive *bool `json:"destructive,omitempty"`
}

func hintsToStore(h domain.ToolHints) *storedHints {
	if h == (domain.ToolHints{}) {
		return nil
	}
	return &storedHints{ReadOnly: h.ReadOnly, Destructive: h.Destructive}
}

func (s *storedHints) hints() domain.ToolHints {
	if s == nil {
		return domain.ToolHints{}
	}
	return domain.ToolHints{ReadOnly: s.ReadOnly, Destructive: s.Destructive}
}
