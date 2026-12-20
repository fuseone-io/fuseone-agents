package httpapi

import (
	"github.com/fuseone/agents/internal/domain"
	"github.com/fuseone/agents/internal/httpapi/openapi"
)

// serverSuggestionFor turns what a tool's own server says about it into a
// suggestion (NT-024), when nothing better or safer applies. Resolved on read
// like the shipped catalogue's, never stored.
//
// None for a native tool, whose effect its connector declares; none when more
// than one definition is on offer, because the hints may describe the one
// the dialog is not showing and a bulk ruling judges them all. The caller
// asks only when the platform has no suggestion of its own: the shipped
// catalogue is reviewed by us, and two suggestions side by side would ask a
// person to arbitrate. Always untrusted, and never an undo.
func serverSuggestionFor(e domain.ToolEntry) *openapi.ServerSuggestion {
	if e.Native || len(e.AlsoOffered) > 0 {
		return nil
	}
	effect, hint, ok := e.Hints.Suggest()
	if !ok {
		return nil
	}
	return &openapi.ServerSuggestion{
		Effect: openapi.Effect(effect.String()), Untrusted: true,
		Hint: openapi.ServerHint(hint),
	}
}

// serverDisagreementFor is the server's word on a ruled tool when it is
// stricter than the ruling (NT-024): a note for whoever reviews the tool, and
// nothing else. Under the same conditions as the suggestion itself.
func serverDisagreementFor(e domain.ToolEntry) *openapi.ServerSuggestion {
	if !e.Effect.Valid() {
		return nil
	}
	word := serverSuggestionFor(e)
	if word == nil {
		return nil
	}
	if said, err := domain.ParseEffect(string(word.Effect)); err != nil || !said.AtLeast(e.Effect) || said == e.Effect {
		return nil
	}
	return word
}
