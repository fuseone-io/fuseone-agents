package domain_test

import (
	"slices"
	"testing"

	"github.com/fuseone/agents/internal/domain"
)

func ruledAs(effect domain.Effect, digest string, also ...string) domain.ToolClassification {
	return domain.ToolClassification{Tool: "jira.edit", Effect: effect, Digest: digest, AlsoJudged: also}
}

// A server answering from two versions at once needs both approvals standing.
func TestKeeping_theSameDecisionAgain_keepsWhatWasAlreadyJudged(t *testing.T) {
	t.Parallel()
	got := ruledAs(domain.EffectRead, "v2").Keeping(ruledAs(domain.EffectRead, "v1", "v0"))
	for _, digest := range []string{"v2", "v1", "v0"} {
		if !got.Judged(digest) {
			t.Errorf("%s is no longer judged: %+v", digest, got)
		}
	}
	if got.Judged("v3") {
		t.Error("a definition nobody judged reads as judged")
	}
}

/*
Another decision starts over. Kept, the older definitions would take the new
one's effect: a definition ruled write would run as read because somebody
called a different text a read.
*/
func TestKeeping_anotherDecision_dropsWhatWasJudgedBefore(t *testing.T) {
	t.Parallel()
	before := ruledAs(domain.EffectWrite, "v1")
	others := map[string]domain.ToolClassification{
		"effect":       ruledAs(domain.EffectRead, "v2"),
		"untrusted":    {Tool: "jira.edit", Effect: domain.EffectWrite, Digest: "v2", Untrusted: true},
		"compensation": {Tool: "jira.edit", Effect: domain.EffectWrite, Digest: "v2", CompensatedBy: "jira.undo"},
		"dedupe": {Tool: "jira.edit", Effect: domain.EffectWrite, Digest: "v2",
			Dedupe: domain.ToolDedupe{WindowSeconds: 60, ArgPaths: []string{"id"}}},
	}
	for name, next := range others {
		if got := next.Keeping(before); got.Judged("v1") {
			t.Errorf("%s changed and v1 is still judged: %+v", name, got)
		}
	}
}

// A ruling from before digests were kept covers any definition. Inheriting
// that would turn one review into a ruling by name again.
func TestKeeping_aRulingThatNamedNoDefinition_isNotInherited(t *testing.T) {
	t.Parallel()
	got := ruledAs(domain.EffectRead, "v2").Keeping(ruledAs(domain.EffectRead, ""))
	if got.Judged("v1") || slices.Contains(got.AlsoJudged, "") {
		t.Errorf("judged = %+v, want v2 alone", got)
	}
}

func TestKeeping_manyVersions_keepsTheNewestWithinTheLimit(t *testing.T) {
	t.Parallel()
	ruling := ruledAs(domain.EffectRead, "v0")
	for range 3 * domain.MaxAlsoJudged {
		ruling = ruledAs(domain.EffectRead, ruling.Digest+"x").Keeping(ruling)
	}
	if len(ruling.AlsoJudged) != domain.MaxAlsoJudged || ruling.AlsoJudged[0] != ruling.Digest[:len(ruling.Digest)-1] {
		t.Errorf("kept %d, first %q", len(ruling.AlsoJudged), ruling.AlsoJudged[0])
	}
}
