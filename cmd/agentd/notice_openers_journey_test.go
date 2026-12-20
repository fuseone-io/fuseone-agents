package main

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/fuseone/agents/internal/domain"
	"github.com/fuseone/agents/internal/httpapi/openapi"
	"github.com/fuseone/agents/internal/testdb"
	"github.com/fuseone/agents/internal/trigger"
	"github.com/fuseone/agents/internal/vault"
)

/*
A run opened from a webhook or from the command line is sealed with the rooms
its agent may notify, as a run started anywhere else is (NT-022). Journeyed
from the doors serve mounts and start builds, over a room an administrator
opted in through the real API.
*/

// noticeOpenerRig is an agent in acme/factory granted the notice tool, and a
// room there that takes notices.
type noticeOpenerRig struct {
	inheritRig
	vault *vault.Vault
	hooks *trigger.PostgresWebhooks
	agent string
	room  string
}

func newNoticeOpenerRig(t *testing.T, triggers []openapi.AgentTrigger) noticeOpenerRig {
	t.Helper()
	pool := testdb.Pool(t)
	// The administration's world encrypts with this key, and the doors must
	// read what it wrote.
	v, err := vault.New(make([]byte, 32), "test")
	if err != nil {
		t.Fatalf("vault: %v", err)
	}
	hooks := webhooksWith(pool, v)
	rig := noticeOpenerRig{inheritRig: newInheritRig(t, hooks), vault: v, hooks: hooks}
	rig.agent, rig.room = rig.run+"-notifier", "notices "+rig.run

	world := readBackWorldOn(t, pool)
	path := "/admin/channels/" + rig.run
	world.removeAtTheEnd(t, path)
	world.put(t, path, map[string]any{"kind": "slack", "token": "notice-openers-bot-secret"})
	world.put(t, path+"/conversations/C-"+strings.ToUpper(rig.run), map[string]any{
		"company": "acme", "area": "factory", "label": rig.room, "mode": "announce", "wants": []string{"notice"},
	})
	rig.publish(t, openapi.AgentDefinition{
		Name: rig.agent, Tools: &[]string{"crm.lookup", string(domain.ToolNotify)}, Triggers: &triggers,
	})
	return rig
}

// sealed is the room names on the opening step of the agent's one run.
func (r noticeOpenerRig) sealed(t *testing.T) []string {
	t.Helper()
	runs, err := r.store.ListRuns(t.Context(), domain.RunFilter{AgentID: domain.AgentID(r.agent)}, "", 2)
	if err != nil || len(runs) != 1 {
		t.Fatalf("runs of %s = %v, %v; want one", r.agent, runs, err)
	}
	steps, err := r.store.Read(t.Context(), runs[0].RunID, domain.FirstSeq)
	if err != nil || len(steps) == 0 {
		t.Fatalf("read %s: %v", runs[0].RunID, err)
	}
	var started domain.RunStartedPayload
	if err := json.Unmarshal(steps[0].Payload, &started); err != nil {
		t.Fatalf("decode: %v", err)
	}
	var names []string
	for _, room := range started.NoticeDestinations {
		names = append(names, room.Name)
	}
	return names
}

func (r noticeOpenerRig) mustSeal(t *testing.T) {
	t.Helper()
	names := r.sealed(t)
	for _, name := range names {
		if name == r.room {
			return
		}
	}
	t.Fatalf("sealed rooms = %q, want %q among them", names, r.room)
}

func TestNoticeJourney_aRunOpenedByAWebhook_isSealedWithItsRooms(t *testing.T) {
	path := "notice-hook/" + time.Now().Format("150405.000000000")
	rig := newNoticeOpenerRig(t, []openapi.AgentTrigger{{
		Type: openapi.AgentTriggerTypeWebhook, Path: &path,
		From: ptrTo(openapi.AgentTriggerFromGithub), Events: &[]string{"issues.opened"},
	}})
	secret, err := rig.hooks.Rotate(t.Context(), trigger.Rotation{Path: path, Agent: domain.AgentID(rig.agent), By: "usr_ana", At: time.Now()})
	if err != nil {
		t.Fatalf("Rotate: %v", err)
	}
	body := `{"action":"opened","repository":{"full_name":"FuseOne-IO/notices","html_url":"https://github.com/FuseOne-IO/notices"},"issue":{"number":5,"title":"x"}}`
	mux := http.NewServeMux()
	webhookDoor(rig.pool, rig.store, rig.vault).Mount(mux)
	req := httptest.NewRequest(http.MethodPost, "/hooks/"+path, strings.NewReader(body))
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(body))
	req.Header.Set("X-Hub-Signature-256", "sha256="+hex.EncodeToString(mac.Sum(nil)))
	req.Header.Set("X-GitHub-Event", "issues")
	req.Header.Set("X-GitHub-Delivery", "delivery-"+rig.run)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("delivery = %d: %s", rec.Code, rec.Body)
	}
	rig.mustSeal(t)
}

func TestNoticeJourney_aRunOpenedFromTheCommandLine_isSealedWithItsRooms(t *testing.T) {
	rig := newNoticeOpenerRig(t, nil)
	_, err := cliOpener(rig.store, rig.pool).Open(t.Context(), trigger.Request{
		Agent: domain.AgentID(rig.agent), IdemKey: "cli:" + rig.run, Trigger: "cli", By: "cli",
	})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	rig.mustSeal(t)
}
