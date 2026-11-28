package httpapi

import (
	"fmt"
	"strings"
	"testing"

	"github.com/fuseone/agents/internal/domain"
	"github.com/fuseone/agents/internal/httpapi/openapi"
)

/*
Several rulings from one confirmation (bulk classification).

Each ruling is authorized and checked against the definition the screen
showed exactly as it would be alone, at its own level, and the batch is
recorded all or none: a refusal of one records nothing and names the tool it
was about, so the screen can say which.
*/

func batchOf(rulings ...openapi.BatchRuling) openapi.ClassifyToolsRequestObject {
	return openapi.ClassifyToolsRequestObject{Body: &openapi.ClassifyToolsJSONRequestBody{Rulings: rulings}}
}

func batchRuling(tool string, level openapi.RulingLevel) openapi.BatchRuling {
	r := openapi.BatchRuling{ToolId: tool, Effect: openapi.EffectRead}
	if level != "" {
		r.Level = &level
	}
	return r
}

// batchStatus names a ClassifyTools answer, and its detail.
func batchStatus(t *testing.T, resp openapi.ClassifyToolsResponseObject, err error) (string, string) {
	t.Helper()
	if err != nil {
		t.Fatalf("ClassifyTools: %v", err)
	}
	switch r := resp.(type) {
	case openapi.ClassifyTools204Response:
		return "204", ""
	case openapi.ClassifyTools400ApplicationProblemPlusJSONResponse:
		return "400", valueOr(r.Detail)
	case openapi.ClassifyTools403ApplicationProblemPlusJSONResponse:
		return "403", valueOr(r.Detail)
	case openapi.ClassifyTools409ApplicationProblemPlusJSONResponse:
		return "409", valueOr(r.Detail)
	}
	t.Fatalf("ClassifyTools = %T", resp)
	return "", ""
}

func TestClassifyTools_recordsEachRulingAtItsOwnLevel(t *testing.T) {
	w := newClassifyWorld(t)
	resp, err := w.api.ClassifyTools(as(domain.RoleCurator), batchOf(
		batchRuling("cx-jira.search", openapi.RulingLevelOwner),
		batchRuling("github.search", ""),
	))
	if got, detail := batchStatus(t, resp, err); got != "204" {
		t.Fatalf("ClassifyTools = %s %q, want 204", got, detail)
	}
	if got := w.storedAt(t, "cx-jira.search"); len(got) != 1 || got[0] != "area/acme/cx" {
		t.Errorf("cx-jira.search rulings at %v, want the owner's at area/acme/cx", got)
	}
	if got := w.storedAt(t, "github.search"); len(got) != 1 || got[0] != "installation//" {
		t.Errorf("github.search rulings at %v, want the platform's", got)
	}
}

// One ruling out of reach refuses the batch, as it would refuse alone, and
// the ruling in reach beside it is not recorded.
func TestClassifyTools_oneRulingOutOfReach_recordsNone_andNamesIt(t *testing.T) {
	w := newClassifyWorld(t)
	resp, err := w.api.ClassifyTools(grantedAt(domain.RoleCurator, cx), batchOf(
		batchRuling("cx-jira.search", openapi.RulingLevelOwner),
		batchRuling("fin-jira.search", openapi.RulingLevelOwner),
	))
	if got, detail := batchStatus(t, resp, err); got != "403" || !strings.Contains(detail, "fin-jira.search") {
		t.Errorf("ClassifyTools = %s %q, want 403 naming fin-jira.search", got, detail)
	}
	if got := w.storedAt(t, "cx-jira.search"); len(got) != 0 {
		t.Errorf("cx-jira.search rulings at %v, want none", got)
	}
}

// A definition that changed while the screen was open refuses the batch, so
// somebody looks again, and the detail says which tool to look at.
func TestClassifyTools_aDefinitionChangedMeanwhile_recordsNone_andNamesIt(t *testing.T) {
	w := newClassifyWorld(t)
	if _, err := w.pool.Exec(t.Context(), `update settings set value = value || '{"digest":"sha256:now"}'
		where kind = 'tool' and name = 'github.search'`); err != nil {
		t.Fatalf("give github.search a definition: %v", err)
	}
	stale := batchRuling("github.search", "")
	stale.Digest = ptr("sha256:then")
	resp, err := w.api.ClassifyTools(as(domain.RoleCurator), batchOf(batchRuling("cx-jira.search", openapi.RulingLevelOwner), stale))
	if got, detail := batchStatus(t, resp, err); got != "409" || !strings.Contains(detail, "github.search") {
		t.Errorf("ClassifyTools = %s %q, want 409 naming github.search", got, detail)
	}
	if got := w.storedAt(t, "cx-jira.search"); len(got) != 0 {
		t.Errorf("cx-jira.search rulings at %v, want none", got)
	}
}

func TestClassifyTools_aBatchItCannotRead_isRefusedAndRecordsNothing(t *testing.T) {
	var tooMany []openapi.BatchRuling
	for i := range 201 {
		tooMany = append(tooMany, batchRuling(fmt.Sprintf("github.tool%d", i), ""))
	}
	unknown := batchRuling("cx-jira.search", "middle")
	for name, batch := range map[string][]openapi.BatchRuling{
		"empty":                {},
		"more than 200":        tooMany,
		"the same tool twice":  {batchRuling("github.search", ""), batchRuling("github.search", "")},
		"a level there is not": {batchRuling("github.search", ""), unknown},
	} {
		t.Run(name, func(t *testing.T) {
			w := newClassifyWorld(t)
			resp, err := w.api.ClassifyTools(as(domain.RoleCurator), batchOf(batch...))
			if got, detail := batchStatus(t, resp, err); got != "400" {
				t.Errorf("ClassifyTools = %s %q, want 400", got, detail)
			}
			if got := w.storedAt(t, "github.search"); len(got) != 0 {
				t.Errorf("github.search rulings at %v, want none", got)
			}
		})
	}
}

// Whoever classifies nowhere is refused before anything is looked up.
func TestClassifyTools_aCallerWhoClassifiesNowhere_isRefused(t *testing.T) {
	w := newClassifyWorld(t)
	resp, err := w.api.ClassifyTools(grantedAt(domain.RoleAuthor, cx), batchOf(batchRuling("cx-jira.search", openapi.RulingLevelOwner)))
	if got, _ := batchStatus(t, resp, err); got != "403" {
		t.Errorf("ClassifyTools = %s, want 403", got)
	}
}

// The platform's level is the platform's administration's in a batch as alone:
// an area's curator ruling there is refused, and its own owner's ruling beside
// it is not recorded either.
func TestClassifyTools_thePlatformsLevel_fromAnAreasCurator_isRefused(t *testing.T) {
	w := newClassifyWorld(t)
	resp, err := w.api.ClassifyTools(grantedAt(domain.RoleCurator, cx), batchOf(
		batchRuling("cx-jira.search", openapi.RulingLevelOwner),
		batchRuling("github.search", openapi.RulingLevelPlatform),
	))
	if got, detail := batchStatus(t, resp, err); got != "403" || !strings.Contains(detail, "github.search") {
		t.Errorf("ClassifyTools = %s %q, want 403 naming github.search", got, detail)
	}
	for _, tool := range []string{"cx-jira.search", "github.search"} {
		if got := w.storedAt(t, tool); len(got) != 0 {
			t.Errorf("%s rulings at %v, want none", tool, got)
		}
	}
}

// A suggestion accepted in bulk keeps its undo: the batch records the
// compensation a ruling names, as a ruling alone does.
func TestClassifyTools_recordsTheUndoARulingNames(t *testing.T) {
	w := newClassifyWorld(t)
	undone := batchRuling("github.search", "")
	undone.CompensatedBy = ptr("github.update_issue")
	resp, err := w.api.ClassifyTools(as(domain.RoleCurator), batchOf(undone))
	if got, detail := batchStatus(t, resp, err); got != "204" {
		t.Fatalf("ClassifyTools = %s %q, want 204", got, detail)
	}
	var undo string
	if err := w.pool.QueryRow(t.Context(), `select coalesce(value->>'compensated_by', '') from settings
		where kind = 'tool_classification' and name = 'github.search'`).Scan(&undo); err != nil {
		t.Fatalf("read the ruling: %v", err)
	}
	if undo != "github.update_issue" {
		t.Errorf("compensated_by = %q, want github.update_issue", undo)
	}
}
