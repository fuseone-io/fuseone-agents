package gate

import "github.com/fuseone/agents/internal/domain"

/*
The work-item claim and link are internal coordination operations (#206,
NT-013), and both are guarded writes (guarded.go): untrusted content steering
them can at worst claim the wrong card, or link the run's own pull request to
the run's own card. They must still be recorded as writes. A claim's answer
depends on every other open run at the moment it is asked, so it is never a
read and never served from a cache — checkContract refuses any other
classification, and a link the run's own record refuses is refused here before
anything is asked.
*/

// coordinationMisclassified is a coordination tool arriving as anything but a
// write — a wiring mistake that would make it cacheable or ladder-bound.
func coordinationMisclassified(r Request) bool {
	return r.Tool.Coordination() && r.Effect != domain.EffectWrite
}

// linkUnmakeable is a link the engine found the run's own record refuses
// before anything is asked: no card held, or a reference that is not a pull
// request of the card's repository. Refused as a contract the model can fix,
// never parked for a person to approve what the ledger would refuse.
func linkUnmakeable(r Request) (string, bool) {
	return r.LinkRefusal, r.Tool == domain.ToolWorkItemLink && r.LinkRefusal != ""
}
