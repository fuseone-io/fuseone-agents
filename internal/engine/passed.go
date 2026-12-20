package engine

import (
	"github.com/fuseone/agents/internal/domain"
	"github.com/fuseone/agents/internal/gate"
)

/*
A read stays reachable after its step (NT-023 decision 2).

Steps close behind a run so that one which has replied cannot go back and act
again. That is a guarantee about effects, and a read has none: closing a
lookup behind the run refused a second look at data it had already seen,
spent a turn on the refusal, and protected nothing. So the turn's surface is
the envelope plus the reads of the steps the run has passed; writes,
destructive and financial tools stay forward-only, and so does a tool nobody
has classified, because a ruling could make it any of those.

The Gate's pack stays the envelope. A passed step's tool reaches the Gate
named by passedStep, and the Gate lets it through only as a read, judged on
the effect it rules on. The offer here is a convenience for the model; the
Gate is the guarantee, so a tool ruled a write after it was offered as a read
is refused.
*/

// effectView is the classification the engine reads a tool's effect from,
// the same view the Gate is handed (Runner.effectOf). Nil reads nothing as a
// read, which keeps every passed step closed.
type effectView func(domain.ToolID) domain.Effect

// OfferedFor is offeredFor from the calls a run has made, exported so the
// end-to-end suite can state the guarantee in an operator's vocabulary.
func OfferedFor(start Start, called []domain.ToolID, effect func(domain.ToolID) domain.Effect) gate.Pack {
	return offeredFor(start, State{Called: called}, effect)
}

// onceEach is effect read once per tool and remembered: one planning's
// classification. Everything a planning derives — what it offers, what it
// names closed, what it names awaiting a ruling — must agree, and a ruling
// landing between two reads of the same tool made them disagree (a passed
// step's read offered, then counted as waiting on the Tools waiting panel).
// The Gate reads its own, once, when the call is made.
func onceEach(effect effectView) effectView {
	seen := map[domain.ToolID]domain.Effect{}
	return func(tool domain.ToolID) domain.Effect {
		e, ok := seen[tool]
		if !ok {
			e = effect(tool)
			seen[tool] = e
		}
		return e
	}
}

// offeredFor is what the model is offered this turn: the envelope, plus the
// reads of the steps the run has passed.
func offeredFor(start Start, state State, effect effectView) gate.Pack {
	open := envelopeForState(start, state)
	reads := passedReads(start, state, open, effect)
	if len(reads) == 0 {
		return open
	}
	return gate.NewPack(append(open.Tools(), reads...)...)
}

func passedReads(start Start, state State, open gate.Pack, effect effectView) []domain.ToolID {
	if effect == nil {
		return nil
	}
	var reads []domain.ToolID
	for _, tool := range closedTools(start, state, open) {
		// A platform tool's reach is envelopeForState's to decide: the
		// notice needs a room, the ticket answer a ticket. Placement in a
		// passed step is no way around either.
		if !tool.PlatformOwned() && effect(tool) == domain.EffectRead {
			reads = append(reads, tool)
		}
	}
	return reads
}

// closedTools is what forward movement has put behind a run: tools of the
// steps before the one it is at that are not on offered, the surface of this
// turn. Judged against that surface — never the bare step union: memory
// learning, a ticket and context artifacts re-offer platform tools whatever
// step anchored them, and a passed step's reads are offered too, so a payload
// calling one of those closed would contradict the prompt it describes.
// Recorded on the planned step so the trail can say the envelope narrowed
// because the run advanced — which otherwise reads exactly like an outage
// (#152). Once each, in step order.
func closedTools(start Start, state State, offered gate.Pack) []domain.ToolID {
	at := StepAt(start, state.Called)
	seen := map[domain.ToolID]bool{}
	var closed []domain.ToolID
	for _, step := range start.Steps[:at] {
		for _, tool := range step.Reaches {
			if offered.Allows(tool) || seen[tool] {
				continue
			}
			seen[tool] = true
			closed = append(closed, tool)
		}
	}
	return closed
}

// passedStep is the step behind the run that reaches tool, for the Gate to
// rule on (gate.Request.PassedStep), identified by its position so an
// unnamed step is still one. The zero value when the envelope still holds
// the tool, when no passed step reaches it, and for a platform tool, whose
// reach never comes from a passed step.
func passedStep(start Start, state State, tool domain.ToolID) gate.StepRef {
	if tool.PlatformOwned() || envelopeForState(start, state).Allows(tool) {
		return gate.StepRef{}
	}
	at := StepAt(start, state.Called)
	if i, ok := stepOf(start.Steps[:at], tool); ok {
		return gate.StepRef{Position: i + 1, Name: start.Steps[i].Name}
	}
	return gate.StepRef{}
}
