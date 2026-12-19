package gate

import (
	"slices"
	"testing"

	"github.com/fuseone/agents/internal/domain"
)

/*
Guarded writes (NT-022) are the platform's own tools whose design bounds the
worst input the model could give them. A qualifying call skips the approval an
untrusted read asks for, the built-in write rule and Copilot. These tests hold
the declarations to that shape and keep everything else from borrowing it.
*/

// The set is the three calls the Gate already excused by hand, whose move into
// declarations changed who decides and not what is decided, and the notice,
// which is the one new waiver NT-022 grants.
func TestGuardedWrites_declareExactlyTheExceptionsAndTheNotice(t *testing.T) {
	t.Parallel()
	if err := validateGuarded(guardedWrites()); err != nil {
		t.Fatalf("the declared set is invalid: %v", err)
	}
	var tools []domain.ToolID
	for _, w := range guardedWrites() {
		tools = append(tools, w.tool)
	}
	want := []domain.ToolID{domain.ToolWorkItemClaim, domain.ToolWorkItemLink, domain.ToolMemorySuggest, domain.ToolNotify}
	if !slices.Equal(tools, want) {
		t.Fatalf("guarded tools = %v, want %v", tools, want)
	}
}

// Only platform code declares, only for a platform tool, only for a write, and
// each with the limits that justify it.
func TestValidateGuarded_badDeclaration_refused(t *testing.T) {
	t.Parallel()
	always := func(Request) bool { return true }
	valid := guardedWrite{tool: domain.ToolWorkItemClaim, effect: domain.EffectWrite, limits: "x", applies: always}
	cases := map[string]func(*guardedWrite){
		"unknown platform id": func(w *guardedWrite) { w.tool = "$fuseone.nothing" },
		"connector tool":      func(w *guardedWrite) { w.tool = "keycloak.sso.disable_client" },
		"mcp tool":            func(w *guardedWrite) { w.tool = "slack.post_message" },
		"read":                func(w *guardedWrite) { w.effect = domain.EffectRead },
		"destructive":         func(w *guardedWrite) { w.effect = domain.EffectDestructive },
		"financial":           func(w *guardedWrite) { w.effect = domain.EffectFinancial },
		"no limits named":     func(w *guardedWrite) { w.limits = "" },
		"no condition":        func(w *guardedWrite) { w.applies = nil },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := valid
			mutate(&w)
			if err := validateGuarded([]guardedWrite{w}); err == nil {
				t.Fatalf("%s accepted", name)
			}
		})
	}
	if err := validateGuarded([]guardedWrite{valid, valid}); err == nil {
		t.Fatal("a tool declared twice accepted")
	}
}

// Nothing borrows the waiver: not a platform tool outside the set, not a
// connector carrying the flags the set reads, not a guarded tool whose call
// fails its own condition or arrives under another classification.
func TestEvaluate_guardedWaiver_isNotBorrowed(t *testing.T) {
	t.Parallel()
	cases := map[string]struct {
		tool    domain.ToolID
		effect  domain.Effect
		pending bool
		proven  bool
		want    domain.Verdict
	}{
		"memory suggestion outside review": {domain.ToolMemorySuggest, domain.EffectWrite, false, false, domain.VerdictRequireApproval},
		"unproven link":                    {domain.ToolWorkItemLink, domain.EffectWrite, false, false, domain.VerdictRequireApproval},
		"ticket answer with every flag":    {domain.ToolTicketAnswer, domain.EffectWrite, true, true, domain.VerdictRequireApproval},
		"context read as a write":          {domain.ToolContextRead, domain.EffectWrite, true, true, domain.VerdictRequireApproval},
		"connector with every flag":        {"keycloak.sso.disable_client", domain.EffectWrite, true, true, domain.VerdictRequireApproval},
		"review suggestion as destructive": {domain.ToolMemorySuggest, domain.EffectDestructive, true, false, domain.VerdictBlock},
		"notice as destructive":            {domain.ToolNotify, domain.EffectDestructive, false, false, domain.VerdictBlock},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := request()
			r.Tool, r.Effect = c.tool, c.effect
			r.Pack = NewPack(c.tool)
			r.Stage = domain.StageCopilot
			r.ArgLabels = domain.NewLabels(domain.LabelUntrusted)
			r.PendingReview, r.LinkProven = c.pending, c.proven
			d := evaluate(t, New(), r)
			if d.Verdict != c.want || d.Guarded != "" {
				t.Fatalf("decision = %s/%s guarded %q, want %s and no waiver", d.Verdict, d.Rule, d.Guarded, c.want)
			}
		})
	}
}

// A qualifying call says so on its decision, so the trail can tell a write
// waived by a declaration from one nobody objected to.
func TestEvaluate_guardedCall_recordsTheDeclarationThatQualifiedIt(t *testing.T) {
	t.Parallel()
	link := claimRequest(domain.StageCopilot, domain.LabelUntrusted)
	link.Tool, link.LinkProven = domain.ToolWorkItemLink, true
	link.Pack = NewPack(domain.ToolWorkItemLink)
	review := claimRequest(domain.StageCopilot, domain.LabelUntrusted)
	review.Tool, review.PendingReview = domain.ToolMemorySuggest, true
	review.Pack = NewPack(domain.ToolMemorySuggest)
	notice := claimRequest(domain.StageCopilot, domain.LabelUntrusted)
	notice.Tool, notice.Pack = domain.ToolNotify, NewPack(domain.ToolNotify)
	cases := map[string]Request{
		"notice":            notice,
		"claim":             claimRequest(domain.StageCopilot, domain.LabelUntrusted),
		"proven link":       link,
		"review suggestion": review,
	}
	for name, r := range cases {
		d := evaluate(t, New(), r)
		if d.Verdict != domain.VerdictAllow || d.Guarded != r.Tool {
			t.Errorf("%s: decision = %s/%s guarded %q, want allow guarded %q", name, d.Verdict, d.Rule, d.Guarded, r.Tool)
		}
	}
}

// An administrator's own rule still governs the notice: a deny blocks it and
// an escalate sends it to a person, in Copilot as in Autonomous (NT-022).
func TestEvaluate_noticeUnderAnAuthoredPolicy_followsThePolicy(t *testing.T) {
	t.Parallel()
	cases := map[domain.PolicyEffect]domain.Verdict{
		domain.PolicyDeny:     domain.VerdictBlock,
		domain.PolicyEscalate: domain.VerdictRequireApproval,
	}
	for effect, want := range cases {
		for _, stage := range []domain.Stage{domain.StageCopilot, domain.StageAutonomous} {
			g := New().WithPolicies(Policies{Hash: "pol_notice", Set: []domain.Policy{{
				Code: "POL-NOTICE", Resource: string(domain.ToolNotify),
				Reach: domain.ReachInstallation, Effect: effect,
				Mode: domain.PolicyEnforce, Enabled: true,
			}}})
			r := claimRequest(stage, domain.LabelUntrusted)
			r.Tool, r.Pack = domain.ToolNotify, NewPack(domain.ToolNotify)
			if d := evaluate(t, g, r); d.Verdict != want || d.Rule != RulePolicy {
				t.Errorf("%s in %s = %s/%s, want %s by the policy", effect, stage, d.Verdict, d.Rule, want)
			}
		}
	}
}
