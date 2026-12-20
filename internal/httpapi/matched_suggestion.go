package httpapi

import (
	"github.com/fuseone/agents/internal/domain"
)

/*
matchedSuggestion is the suggestion in force a ruling equals (NT-024), or
none. The suggestion in force is the one the console offers: the shipped
catalogue's where it has one, whatever the server says, else the server's own
hints, which are offered only with a single definition on offer.

Equal means the same effect and the same untrusted mark. A catalogue entry
that says nothing of untrusted is filled as untrusted, so that is what it
suggests; the server's word is always untrusted. Derived here, when the
ruling is made, from the catalogue this listing holds: the request carries no
such field, so a client cannot claim one.
*/
func (s *Server) matchedSuggestion(ruling domain.ToolClassification, entry *domain.ToolEntry) domain.SuggestionSource {
	effect := ruling.Effect.String()
	if known := s.suggestionFor(ruling.Tool); known != nil {
		untrusted := known.Untrusted == nil || *known.Untrusted
		if string(known.Effect) == effect && untrusted == ruling.Untrusted {
			return domain.SuggestionKnown
		}
		return ""
	}
	if entry == nil {
		return ""
	}
	if word := serverSuggestionFor(*entry); word != nil && string(word.Effect) == effect && ruling.Untrusted {
		return domain.SuggestionServerHints
	}
	return ""
}
