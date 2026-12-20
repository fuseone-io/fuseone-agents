package domain

import "testing"

func TestToolHints_suggest_onlyFromWhatTheServerStated(t *testing.T) {
	t.Parallel()

	yes, no := true, false
	for _, one := range []struct {
		name   string
		hints  ToolHints
		effect Effect
		hint   ToolHint
		ok     bool
	}{
		// No annotations, `annotations: {}`, a title alone and
		// `readOnlyHint: false` all reach here as the zero value: the SDK
		// cannot tell them apart, and none of them states anything.
		{name: "nothing stated", hints: ToolHints{}},
		{name: "read-only", hints: ToolHints{ReadOnly: true}, effect: EffectRead, hint: HintReadOnly, ok: true},
		{name: "not destructive", hints: ToolHints{Destructive: &no}, effect: EffectWrite, hint: HintNotDestructive, ok: true},
		{name: "destructive", hints: ToolHints{Destructive: &yes}, effect: EffectDestructive, hint: HintDestructive, ok: true},
		// The protocol reads destructiveHint only when the tool is not
		// read-only.
		{name: "read-only wins", hints: ToolHints{ReadOnly: true, Destructive: &yes}, effect: EffectRead, hint: HintReadOnly, ok: true},
	} {
		t.Run(one.name, func(t *testing.T) {
			t.Parallel()
			effect, hint, ok := one.hints.Suggest()
			if ok != one.ok || effect != one.effect || hint != one.hint {
				t.Errorf("Suggest() = %v, %q, %v; want %v, %q, %v", effect, hint, ok, one.effect, one.hint, one.ok)
			}
		})
	}
}

func TestToolHints_suggest_neverFinancial(t *testing.T) {
	t.Parallel()

	yes, no := true, false
	for _, h := range []ToolHints{{}, {ReadOnly: true}, {Destructive: &yes}, {Destructive: &no}} {
		if effect, _, _ := h.Suggest(); effect == EffectFinancial {
			t.Errorf("%+v suggested financial: no hint says a tool moves money", h)
		}
	}
}
