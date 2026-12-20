package gate

import (
	"strings"
	"testing"

	"github.com/fuseone/agents/internal/domain"
)

/*
A read stays reachable after its step; nothing else does (NT-023 decision 2).

The engine names the step a tool belongs to when the run has moved past it,
and the Gate decides with the effect it rules on everywhere else. Judging the
effect here, rather than trusting the engine's earlier view of it, is what
keeps a tool reclassified from read to write between planning and acting
from crossing as the read it was when it was offered.
*/
func TestEvaluate_aToolFromAPassedStep(t *testing.T) {
	t.Parallel()
	for _, one := range []struct {
		effect  domain.Effect
		allowed bool
	}{
		{domain.EffectRead, true},
		{domain.EffectWrite, false},
		{domain.EffectDestructive, false},
		{domain.EffectFinancial, false},
		// Unclassified fails closed, and under capability rather than
		// contract: the step it belongs to is the reason it is out of reach.
		{domain.EffectUnknown, false},
	} {
		t.Run(one.effect.String(), func(t *testing.T) {
			t.Parallel()
			r := request()
			r.Tool, r.Effect = "crm.lookup", one.effect
			r.Pack = NewPack("crm.reply")
			r.PassedStep = StepRef{Position: 1, Name: "Identificar"}

			d := evaluate(t, New(), r)

			if one.allowed && d.Verdict != domain.VerdictAllow {
				t.Errorf("verdict = %v (%s: %s), want allow", d.Verdict, d.Rule, d.Reason)
			}
			if !one.allowed && (d.Verdict != domain.VerdictBlock || d.Rule != RuleCapability) {
				t.Errorf("verdict = %v by %q, want block by %q", d.Verdict, d.Rule, RuleCapability)
			}
			if !one.allowed && !strings.Contains(d.Reason, `step "Identificar", which this run has passed`) {
				t.Errorf("reason = %q, want it to name the step the run has passed", d.Reason)
			}
		})
	}
}

func TestEvaluate_aReadOutsideThePackWithNoPassedStep_isStillOutside(t *testing.T) {
	t.Parallel()

	// Being a read is not a way in. Only a tool the engine placed behind the
	// run crosses on its effect; one no step ever reached stays refused.
	r := request()
	r.Tool, r.Effect = "crm.lookup", domain.EffectRead
	r.Pack = NewPack("crm.reply")

	d := evaluate(t, New(), r)

	if d.Verdict != domain.VerdictBlock || !strings.Contains(d.Reason, "outside the run's capability pack") {
		t.Errorf("verdict = %v (%s), want the plain capability refusal", d.Verdict, d.Reason)
	}
}

func TestEvaluate_aToolFromAnUnnamedPassedStep_isJudgedTheSame(t *testing.T) {
	t.Parallel()

	// A step with no name is still a step: the read crosses and the write
	// is refused naming the step by its position.
	r := request()
	r.Pack = NewPack("crm.reply")
	r.PassedStep = StepRef{Position: 2}

	r.Tool, r.Effect = "crm.lookup", domain.EffectRead
	if d := evaluate(t, New(), r); d.Verdict != domain.VerdictAllow {
		t.Errorf("read: verdict = %v (%s), want allow", d.Verdict, d.Reason)
	}
	r.Tool, r.Effect = "crm.note", domain.EffectWrite
	if d := evaluate(t, New(), r); !strings.Contains(d.Reason, "belongs to step 2, which this run has passed") {
		t.Errorf("write: reason = %q, want it to name step 2", d.Reason)
	}
}
