package domain

// RecordedScope is a scope as a step records it. Its own type, so the ledger's
// JSON keeps one shape whatever happens to Scope's encoding.
type RecordedScope struct {
	Company CompanyID `json:"company"`
	Area    AreaID    `json:"area,omitempty"`
}

// RecordScope is s, as a step records it.
func RecordScope(s Scope) *RecordedScope {
	return &RecordedScope{Company: s.Company, Area: s.Area}
}

// RecordScopes is scopes, as a step records them; nil for none.
func RecordScopes(scopes []Scope) []RecordedScope {
	if len(scopes) == 0 {
		return nil
	}
	out := make([]RecordedScope, 0, len(scopes))
	for _, s := range scopes {
		out = append(out, *RecordScope(s))
	}
	return out
}

// Scope is the recorded scope back.
func (r RecordedScope) Scope() Scope { return Scope{Company: r.Company, Area: r.Area} }
