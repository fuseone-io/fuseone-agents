package gate

import (
	"errors"
	"fmt"
	"slices"

	"github.com/fuseone/agents/internal/domain"
)

/*
Guarded writes (NT-022).

Three checks exist to put a person in front of a write: the approval an
untrusted read asks for, the built-in "writes require approval" rule, and
Copilot. A guarded call skips those three, because the tool's own design bounds
the worst input the model could give it. Every other check still holds: the
pack, scope, contract, data barrier, authored policies, idempotency, budget,
and the draft stage, which never acts unsupervised.

Only this list declares one. An MCP annotation, a name prefix or an operator's
classification grants nothing: a declaration names an exact platform tool, the
effect its calls must be classified as, the condition a particular call must
meet, and the limits its implementation enforces. The engine executes these
ids itself and never hands them to a tool server, so a server registering a
colliding name gains nothing.

Adding a declaration changes what the built-in checks decide, so it bumps
policyVersion. Moving the hand-written exceptions here did not: the same calls
qualify under the same conditions.
*/
type guardedWrite struct {
	tool   domain.ToolID
	effect domain.Effect
	// limits is what bounds the worst input, in one sentence. Each limit has
	// a test beside the tool that feeds it that input.
	limits string
	// applies is the condition one call must meet. A call of the tool that
	// fails it is an ordinary write.
	applies func(Request) bool
}

func guardedWrites() []guardedWrite {
	return []guardedWrite{
		{
			// #206, NT-013: changes only the platform's record of which run
			// works on which card; steered, it can at worst claim the wrong card.
			tool: domain.ToolWorkItemClaim, effect: domain.EffectWrite,
			limits:  "one card per run, recorded in the platform's own ledger",
			applies: func(Request) bool { return true },
		},
		{
			// #204: proven from the run's own record, so a steered link can at
			// worst link the run's own pull request to the run's own card.
			tool: domain.ToolWorkItemLink, effect: domain.EffectWrite,
			limits:  "the run's own pull request, to the card the run holds",
			applies: func(r Request) bool { return r.LinkProven },
		},
		{
			// A suggestion that only enters the review queue changes nothing a
			// person has not yet approved.
			tool: domain.ToolMemorySuggest, effect: domain.EffectWrite,
			limits:  "enters the review queue, never memory itself",
			applies: func(r Request) bool { return r.PendingReview },
		},
		{
			// NT-022: the tool refuses before queuing anything that falls
			// outside these, so every call it accepts is one of them, and a
			// call it refuses changes nothing. Checked in the tool rather
			// than here because replay re-decides from what the ledger
			// holds, and a condition computed by the engine is not in it.
			tool: domain.ToolNotify, effect: domain.EffectWrite,
			limits: "a room sealed at run start and still opted in, 1–3,000 characters " +
				"under the platform's own header, no secret, 5 per run and 200 per room per day",
			applies: func(Request) bool { return true },
		},
	}
}

// validateGuarded refuses a declaration that could waive more than it
// should. Run once at startup: a bad entry is a programming error.
func validateGuarded(ws []guardedWrite) error {
	var errs []error
	seen := map[domain.ToolID]bool{}
	for _, w := range ws {
		switch {
		case !slices.Contains(domain.PlatformTools(), w.tool):
			errs = append(errs, fmt.Errorf("%q is not a platform tool", w.tool))
		case w.effect != domain.EffectWrite:
			errs = append(errs, fmt.Errorf("%q: only a write can be guarded, not %s", w.tool, w.effect))
		case w.limits == "" || w.applies == nil:
			errs = append(errs, fmt.Errorf("%q: a declaration names its limits and its condition", w.tool))
		case seen[w.tool]:
			errs = append(errs, fmt.Errorf("%q is declared twice", w.tool))
		}
		seen[w.tool] = true
	}
	return errors.Join(errs...)
}

func init() {
	if err := validateGuarded(guardedWrites()); err != nil {
		panic(fmt.Sprintf("gate: invalid guarded writes: %v", err))
	}
}

// guardedCall answers the declaration this call qualifies under, if any.
func guardedCall(r Request) (domain.ToolID, bool) {
	for _, w := range guardedWrites() {
		if w.tool == r.Tool && w.effect == r.Effect && w.applies(r) {
			return w.tool, true
		}
	}
	return "", false
}

func guarded(r Request) bool {
	_, ok := guardedCall(r)
	return ok
}
