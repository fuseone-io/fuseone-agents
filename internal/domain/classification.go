package domain

import "slices"

// ToolClassification is the Curator's ruling about one tool.
//
// It lives in the domain because two packages that must not know about each
// other both speak it: the catalogue that enforces it and the administration
// that records it. Neither imports the other; they meet on this type.
type ToolClassification struct {
	// Scope is where the ruling is stored (NT-019): the installation's is the
	// platform's, which wins; the owner's is the scope of the tool's server.
	// Zero is a ruling read before rulings had a scope, when every one was
	// the platform's.
	Scope  Scope
	Tool   ToolID
	Effect Effect
	// Untrusted marks a tool whose results carry data the platform did not
	// author. Reading one taints the run, which is what makes a later write
	// stop for a person (PRD SE-06).
	Untrusted bool
	// CompensatedBy is the tool that undoes this one (PRD SE-08).
	//
	// Ruled here, with the effect, because they are one judgement by one
	// person: what a tool does to the world and how to take it back are the
	// same question, and an author who chose their own compensation would be
	// deciding what "undone" means for a system they may not operate.
	//
	// Empty is the ordinary case and an honest one. Most writes cannot be
	// taken back — a sent email is sent — and a platform that invented a
	// compensation for one would be claiming to undo something it cannot.
	CompensatedBy ToolID

	// Dedupe declares the stable argument fields that make this effect the
	// same external act across runs. It is a Curator decision for the same
	// reason Effect is: a model must not decide that its next call is safe to
	// repeat or broad enough to suppress another tenant's action.
	Dedupe ToolDedupe

	/*
		Digest names the definition that was judged.

		A tool id is a string, and what a Curator read before saying "this only
		reads" was a description and a schema. A server may change both
		tomorrow and keep the name, and a ruling keyed by the name alone would
		carry forward onto a tool nobody has looked at — the one path by which
		an effect reaches production unjudged.

		The same shape as an approval carrying the step it approved. A decision
		that does not say what it was about is a decision about whatever is
		there now.

		Empty means a ruling recorded before this was kept, and it still
		applies: the honest reading of an absent digest is "we did not write
		down what was judged", not "it was about something else". Refusing
		those would stop every agent on an installation to add a check.
	*/
	Digest string

	// AlsoJudged are the other definitions this same decision was made about,
	// newest first. A server may answer from two versions at once, a worker
	// getting one and its neighbour the other, so approving the second must
	// not take the first away.
	AlsoJudged []string

	// By and Reason record who ruled and why. Classification is the single
	// point where write access enters the system, so it is never anonymous.
	By     UserID
	Reason string

	// MatchedSuggestion is the suggestion in force this ruling equals, if any
	// (NT-024). Derived by the server when the ruling is made, never taken
	// from the client. A coincidence, not an acceptance: a person who chose
	// the same effect on their own is recorded the same way.
	MatchedSuggestion SuggestionSource
}

// MaxAlsoJudged bounds the definitions one ruling remembers beside its own. A
// server that rolls out daily must not grow the row forever, and one older
// than this many changes coming back is reviewed again.
const MaxAlsoJudged = 50

// Judged reports whether this ruling is about the definition. One recorded
// before definitions were named is about whichever is there.
func (c ToolClassification) Judged(digest string) bool {
	return c.Digest == "" || c.Digest == digest || slices.Contains(c.AlsoJudged, digest)
}

/*
Keeping is the ruling with what the one it replaces had already judged.

Only when both decide the same. A definition ruled write must not become a
read because somebody called a different text a read, so another decision
stands for the definitions it names and the rest are reviewed again. A ruling
that named no definition gives nothing to keep.
*/
func (c ToolClassification) Keeping(before ToolClassification) ToolClassification {
	known := slices.Clone(c.AlsoJudged)
	if before.Digest != "" && c.sameDecision(before) {
		known = append(append(known, before.Digest), before.AlsoJudged...)
	}
	c.AlsoJudged = nil
	for _, digest := range known {
		if digest == "" || digest == c.Digest || slices.Contains(c.AlsoJudged, digest) {
			continue
		}
		if len(c.AlsoJudged) == MaxAlsoJudged {
			break
		}
		c.AlsoJudged = append(c.AlsoJudged, digest)
	}
	return c
}

func (c ToolClassification) sameDecision(o ToolClassification) bool {
	return c.Effect == o.Effect && c.Untrusted == o.Untrusted && c.CompensatedBy == o.CompensatedBy &&
		c.Dedupe.WindowSeconds == o.Dedupe.WindowSeconds && slices.Equal(c.Dedupe.ArgPaths, o.Dedupe.ArgPaths)
}
