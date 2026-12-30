package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/fuseone/agents/internal/auth"
	"github.com/fuseone/agents/internal/domain"
	"github.com/fuseone/agents/internal/httpapi"
	"github.com/fuseone/agents/internal/ledger"
	"github.com/fuseone/agents/internal/settings"
	"github.com/fuseone/agents/internal/spec"
	"github.com/fuseone/agents/internal/testdb"
	"github.com/fuseone/agents/internal/vault"
)

/*
Who may see and pick a conversation's askers, through the router serve uses (NT-026). Each
test began as a reproduction from review: a sub-area shown the list of an inherited room
that names a sibling area's person; a platform curator answered for the installation's
room the save refuses them; a scope no save accepts answered with the installation's
people.
*/

const reviewConn = "/admin/channels/review-slack"
const reviewPicker = "/admin/conversation-askers?company="

var reviewCompany = domain.Scope{Company: "acme"}
var reviewPlatform = domain.Scope{Company: "default", Area: "platform"}
var reviewRoot = domain.Scope{Company: domain.Installation}

type reviewWorld struct {
	*readBackWorld
	cx, ops, global string
	registry        *spec.Registry
}

func newReviewWorld(t *testing.T) reviewWorld {
	t.Helper()
	pool := testdb.Isolated(t)
	v, err := vault.New(make([]byte, 32), "test")
	if err != nil {
		t.Fatal(err)
	}
	store := settings.NewStore(pool, v)
	api, _ := withConversations(httpapi.NewServer(ledger.NewMemory(), "test"), pool, store, askersDrivers{})
	api.WithAgents(spec.NewRegistry(pool))
	dir := auth.NewPostgres(pool)
	person := func(sub string, at domain.Scope) string {
		return personWith(t, dir, sub, domain.Grant{Scope: at, Role: domain.RoleAuthor})
	}
	w := reviewWorld{&readBackWorld{route: apiHandlerFor(api), store: store}, person("local-cx", journeyCX), person("local-ops", journeyOps), person("all-companies", reviewRoot), spec.NewRegistry(pool)}
	got := w.call(t, etagCall{method: http.MethodPut, path: reviewConn, at: reviewRoot, body: map[string]any{"kind": "slack", "token": "xoxb-test"}})
	if got.Code != http.StatusNoContent {
		t.Fatalf("connection %d %s", got.Code, got.Body)
	}
	return w
}

func (w reviewWorld) put(t *testing.T, at domain.Scope, role domain.Role, room string, scope domain.Scope, extra map[string]any) *httptest.ResponseRecorder {
	t.Helper()
	body := map[string]any{"company": scope.Company, "area": scope.Area}
	for k, v := range extra {
		body[k] = v
	}
	return w.call(t, etagCall{method: "PUT", path: reviewConn + "/conversations/" + room, at: at, role: role, body: body})
}

func (w reviewWorld) get(t *testing.T, at domain.Scope, role domain.Role, path string) *httptest.ResponseRecorder {
	t.Helper()
	return w.call(t, etagCall{method: "GET", path: path, at: at, role: role})
}

func TestConversationAskers_installationPicker_answersOnlyWhoMaySaveThere(t *testing.T) {
	w := newReviewWorld(t)
	for _, tc := range []struct {
		name string
		at   domain.Scope
		role domain.Role
		want int
	}{
		{"installation-admin", reviewRoot, domain.RoleAdmin, 200},
		{"platform-curator", reviewPlatform, domain.RoleCurator, 403},
		{"platform-admin", reviewPlatform, domain.RoleAdmin, 403},
		{"installation-curator", reviewRoot, domain.RoleCurator, 200},
		{"area-curator", journeyCX, domain.RoleCurator, 403},
	} {
		t.Run(tc.name, func(t *testing.T) {
			put := w.put(t, tc.at, tc.role, "C-all", reviewRoot, map[string]any{"mode": "announce", "askers": []string{w.global}})
			get := w.get(t, tc.at, tc.role, reviewPicker+"%2A")
			t.Logf("PUT=%d GET=%d includes installation user=%t", put.Code, get.Code, strings.Contains(get.Body.String(), w.global))
			if (put.Code == 204) != (tc.want == 200) || (put.Code != 204 && put.Code != 403) {
				t.Fatalf("unexpected PUT=%d %s", put.Code, put.Body)
			}
			if get.Code != tc.want {
				t.Errorf("picker=%d, want %d. PUT=%d", get.Code, tc.want, put.Code)
			}
		})
	}
}

func TestConversationAskers_inheritedConversation_hidesItsListFromASubArea(t *testing.T) {
	w := newReviewWorld(t)
	for _, tc := range []struct {
		id    string
		scope domain.Scope
		who   string
	}{
		{"C-company", reviewCompany, w.ops}, {"C-cx", journeyCX, w.cx}, {"C-ops", journeyOps, w.ops},
	} {
		got := w.put(t, tc.scope, domain.RoleCurator, tc.id, tc.scope, map[string]any{"askers": []string{tc.who}})
		if got.Code != 204 {
			t.Fatalf("PUT %s=%d %s", tc.id, got.Code, got.Body)
		}
	}
	for _, role := range []domain.Role{domain.RoleCurator, domain.RoleAdmin} {
		t.Run(string(role), func(t *testing.T) {
			get := w.get(t, journeyCX, role, "/admin/channels")
			picker := w.get(t, journeyCX, role, reviewPicker+"acme")
			direct := w.get(t, journeyCX, role, reviewConn)
			areaPicker := w.get(t, journeyCX, role, reviewPicker+"acme&area=cx")
			t.Logf("GET channels=%d, company picker=%d, connection=%d, ops id in CX picker=%t, ops id in channels=%t", get.Code, picker.Code, direct.Code, strings.Contains(areaPicker.Body.String(), w.ops), strings.Contains(get.Body.String(), w.ops))
			if get.Code != 200 || picker.Code != 403 || direct.Code != 403 || areaPicker.Code != 200 || strings.Contains(areaPicker.Body.String(), w.ops) {
				t.Fatal("unexpected controls")
			}
			var data struct {
				Items []struct {
					Conversations []struct {
						ID               string
						Askers           []string
						RestrictedAskers bool
					}
				}
			}
			if err := json.Unmarshal(get.Body.Bytes(), &data); err != nil {
				t.Fatal(err)
			}
			seen := map[string][]string{}
			for _, i := range data.Items {
				for _, r := range i.Conversations {
					seen[r.ID] = r.Askers
					if !r.RestrictedAskers {
						t.Errorf("%s is restricted and not said to be", r.ID)
					}
				}
			}
			if _, ok := seen["C-ops"]; ok {
				t.Error("sibling room shown")
			}
			if !slices.Equal(seen["C-cx"], []string{w.cx}) {
				t.Error("own room's list missing")
			}
			if _, ok := seen["C-company"]; !ok {
				t.Error("inherited room missing")
			}
			if slices.Contains(seen["C-company"], w.ops) {
				t.Error("inherited company room disclosed the id of an asker from sibling area ops")
			}
			permitted := w.get(t, reviewCompany, role, "/admin/channels")
			if permitted.Code != 200 || !strings.Contains(permitted.Body.String(), w.ops) {
				t.Error("company operator cannot see their list")
			}
		})
	}
}

func TestConversationAskers_installationConversation_listShownOnlyToItsConfigurers(t *testing.T) {
	w := newReviewWorld(t)
	put := w.put(t, reviewRoot, domain.RoleAdmin, "C-all", reviewRoot, map[string]any{"mode": "announce", "askers": []string{w.global}})
	if put.Code != 204 {
		t.Fatalf("PUT=%d %s", put.Code, put.Body)
	}
	for _, at := range []domain.Scope{reviewRoot, reviewPlatform, journeyCX} {
		for _, path := range []string{"/admin/channels", reviewConn} {
			r := w.get(t, at, domain.RoleCurator, path)
			exposed := strings.Contains(r.Body.String(), w.global)
			if r.Code == http.StatusOK && !strings.Contains(r.Body.String(), `"restrictedAskers":true`) {
				t.Errorf("GET %s as %s: the restricted room is not said to be restricted", path, at)
			}
			t.Logf("GET %s as %s = %d, contains installation askers %t", path, at, r.Code, exposed)
			if (at == reviewRoot) != exposed {
				t.Errorf("scope %s: askers visibility %t", at, exposed)
			}
		}
	}
}

func TestConversationAskers_saveAndPicker_roundTripThroughTheRouter(t *testing.T) {
	w := newReviewWorld(t)
	for _, step := range []struct {
		name       string
		body       map[string]any
		want       int
		restricted bool
	}{
		{"initial", map[string]any{"askers": []string{w.cx, w.cx}}, 204, true},
		{"omitted", map[string]any{"label": "x"}, 204, true},
		{"spaces", map[string]any{"askers": []string{"\t", "\u2003"}}, 400, true},
		{"sibling", map[string]any{"askers": []string{w.ops}}, 400, true},
		{"null", map[string]any{"askers": nil}, 204, true},
		{"empty", map[string]any{"askers": []string{}}, 204, false},
	} {
		r := w.put(t, journeyCX, domain.RoleCurator, "C-cx", journeyCX, step.body)
		if r.Code != step.want {
			t.Fatalf("PUT %s=%d %s", step.name, r.Code, r.Body)
		}
		get := w.get(t, reviewRoot, domain.RoleAdmin, reviewConn)
		var data struct {
			Conversations []struct {
				ID     string
				Askers *[]string
			}
		}
		if err := json.Unmarshal(get.Body.Bytes(), &data); err != nil || get.Code != 200 || len(data.Conversations) != 1 {
			t.Fatalf("read %d %s", get.Code, get.Body)
		}
		ids := data.Conversations[0].Askers
		if (ids != nil) != step.restricted || ids != nil && !slices.Equal(*ids, []string{w.cx}) {
			t.Errorf("after %s: list %v", step.name, ids)
		}
	}
	for _, role := range []domain.Role{domain.RoleCurator, domain.RoleAdmin, domain.RoleApprover, domain.RoleAuditor, domain.RoleAuthor} {
		r := w.get(t, journeyCX, role, reviewPicker+"acme&area=cx")
		if role != domain.RoleAdmin && role != domain.RoleCurator {
			if r.Code != 403 {
				t.Errorf("GET for %s: %d", role, r.Code)
			}
			continue
		}
		var data struct{ Items []map[string]string }
		if err := json.Unmarshal(r.Body.Bytes(), &data); err != nil || r.Code != 200 || len(data.Items) != 2 {
			t.Fatalf("read %d %s", r.Code, r.Body)
		}
		for _, v := range data.Items {
			if len(v) != 2 || v["id"] == "" || v["display"] == "" || v["id"] == w.ops {
				t.Error("unexpected picker item")
			}
		}
	}
}

func TestConversationAskers_invalidPickerScope_answersNobody(t *testing.T) {
	w := newReviewWorld(t)
	for _, q := range []string{"%2A&area=cx", "", "&area=cx"} {
		scope := domain.Scope{Area: "cx"}
		if q == "" {
			scope.Area = ""
		} else if strings.HasPrefix(q, "%2A") {
			scope.Company = domain.Installation
		}
		put := w.put(t, reviewPlatform, domain.RoleCurator, "C-invalid", scope, map[string]any{"askers": []string{w.global}})
		t.Logf("PUT for invalid scope=%d", put.Code)
		r := w.get(t, reviewPlatform, domain.RoleCurator, reviewPicker+q)
		t.Logf("company=%s => %d, installation person=%t", q, r.Code, strings.Contains(r.Body.String(), w.global))
		if r.Code != http.StatusBadRequest || put.Code != http.StatusBadRequest || strings.Contains(r.Body.String(), w.global) {
			t.Errorf("company=%s: picker %d, save %d; want both refused with 400 and nobody named", q, r.Code, put.Code)
		}
	}
}

func TestConversationAskers_namedAgent_pickerAndSaveAgree(t *testing.T) {
	w := newReviewWorld(t)
	definition, err := spec.Parse("helper.agent.md", []byte("---\nid: helper\nname: Helper\narea: cx\nprovider: openai\nmodel: test-model\ntools:\n  - crm.lookup\nbudget:\n  micros: 500000\n  steps: 60\ntriggers:\n  - { type: channel }\n---\n\nAnswer what you are asked.\n"))
	if err != nil {
		t.Fatal(err)
	}
	if err = w.registry.Publish(t.Context(), definition, "usr_admin", "acme"); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		path    string
		cx, ops bool
	}{
		{"acme", true, true}, {"acme&agent=helper", true, false}, {"acme&area=ops&agent=helper", false, false}, {"acme&agent=unknown", false, false},
	} {
		r := w.get(t, reviewCompany, domain.RoleAdmin, reviewPicker+tc.path)
		if r.Code != 200 || strings.Contains(r.Body.String(), w.cx) != tc.cx || strings.Contains(r.Body.String(), w.ops) != tc.ops {
			t.Errorf("picker %s=%d %s", tc.path, r.Code, r.Body)
		}
		if !tc.cx && !tc.ops && strings.TrimSpace(r.Body.String()) != "{\"items\":[]}" {
			t.Errorf("unexpected empty result %s", r.Body)
		}
	}
	for _, tc := range []struct {
		who  string
		want int
	}{{w.cx, 204}, {w.ops, 400}} {
		r := w.put(t, reviewCompany, domain.RoleAdmin, "C-company", reviewCompany, map[string]any{"agent": "helper", "askers": []string{tc.who}})
		if r.Code != tc.want {
			t.Errorf("PUT=%d %s", r.Code, r.Body)
		}
	}
}
