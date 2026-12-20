package notify_test

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/fuseone/agents/internal/channel"
	"github.com/fuseone/agents/internal/domain"
	"github.com/fuseone/agents/internal/engine"
	"github.com/fuseone/agents/internal/notify"
)

/*
$fuseone.notify's guards (NT-022) live in the tool, because the Gate waives the
approval for every call of it: a call the tool refuses must change nothing, and
no approval can release one. Each guard is fed the input it exists to stop.
*/

// rooms answers whether a binding still qualifies.
type rooms struct{ eligible map[string]bool }

func (r rooms) NoticeRoom(_ context.Context, _ domain.Scope, _ domain.AgentID, b domain.NoticeDestination) (channel.Conversation, bool, error) {
	if !r.eligible[b.Channel+"/"+b.Conversation] {
		return channel.Conversation{}, false, nil
	}
	return channel.Conversation{Channel: b.Channel, ID: b.Conversation}, true, nil
}

var (
	opsA = domain.NoticeDestination{Name: "ops (slack-a C0A)", Channel: "slack-a", Conversation: "C0A"}
	opsB = domain.NoticeDestination{Name: "ops (slack-b C0B)", Channel: "slack-b", Conversation: "C0B"}
)

type fixture struct {
	layer   *notify.Layer
	queue   *notify.Memory
	content *engine.MemoryContent
}

func newFixture() fixture {
	f := fixture{queue: notify.NewMemory(), content: engine.NewMemoryContent()}
	eligible := rooms{eligible: map[string]bool{"slack-main/C0OPS": true, "slack-a/C0A": true, "slack-b/C0B": true}}
	f.layer = notify.NewLayer(nil, nil, f.content, f.queue, eligible)
	return f
}

func notifyCall(args string) engine.Call {
	return engine.Call{
		RunID: "run-1", Seq: 7, Scope: domain.Scope{Company: "acme", Area: "sec"}, AgentID: "fraud-sentinel",
		Tool: domain.ToolNotify, Args: []byte(args), IdemKey: "run-1/7", At: t0,
		NoticeDestinations: []domain.NoticeDestination{ops, opsA, opsB},
		Labels:             domain.NewLabels(domain.LabelUntrusted),
	}
}

func argsOf(destination, text string) string {
	raw, _ := json.Marshal(map[string]string{"destination": destination, "text": text})
	return string(raw)
}

func TestNotify_aValidCall_queuesTheWordsForTheBoundRoom(t *testing.T) {
	t.Parallel()
	f := newFixture()
	got, err := f.layer.Invoke(t.Context(), notifyCall(argsOf("#sec-ops", "  Two IPs blocked.\nSee the run.  ")))
	if err != nil || got.Failed {
		t.Fatalf("Invoke = %+v, %v; want queued", got, err)
	}
	result, _ := f.content.Get(t.Context(), got.ResultRef)
	if string(result) != `{"destination":"#sec-ops","queued":true}` {
		t.Errorf("result = %s", result)
	}

	pending := mustClaim(t, f.queue, t0)
	if pending.Room != ops || pending.Run != "run-1" || pending.Key != "run-1/7" {
		t.Fatalf("queued %+v, want the sealed binding under the call's key", pending.Entry)
	}
	words, err := f.content.Get(t.Context(), pending.TextRef)
	if err != nil || string(words) != "Two IPs blocked.\nSee the run." {
		t.Fatalf("stored words = %q, %v; want the trimmed text", words, err)
	}
	if pending.TextDigest != notify.Digest(words) {
		t.Errorf("digest = %q, want the stored words' digest", pending.TextDigest)
	}
}

func TestNotify_theSameCallAgain_answersQueuedAndQueuesNothingMore(t *testing.T) {
	t.Parallel()
	f := newFixture()
	call := notifyCall(argsOf("#sec-ops", "once"))
	for range 2 {
		if got, err := f.layer.Invoke(t.Context(), call); err != nil || got.Failed {
			t.Fatalf("Invoke = %+v, %v", got, err)
		}
	}
	mustClaim(t, f.queue, t0)
	if _, again, _ := f.queue.Claim(t.Context(), t0, 0); again {
		t.Fatal("the repeated call queued a second notice")
	}
}

func TestNotify_aFailedGuard_refusesAndQueuesNothing(t *testing.T) {
	t.Parallel()
	secret := notifyCall(argsOf("#sec-ops", "fine words"))
	secret.Labels = domain.NewLabels(domain.LabelUntrusted, domain.LabelSecret)
	ticket := notifyCall(argsOf("#sec-ops", "fine words"))
	ticket.Ticket = domain.TicketContext{Ref: domain.TicketRef{Key: "t-1", Revision: 1}}
	revoked := notifyCall(argsOf("gone", "fine words"))
	revoked.NoticeDestinations = append(revoked.NoticeDestinations,
		domain.NoticeDestination{Name: "gone", Channel: "slack-main", Conversation: "C0GONE"})

	cases := map[string]struct {
		call engine.Call
		code string
	}{
		"ticket run":          {ticket, notify.CodeTicketRun},
		"extra field":         {notifyCall(`{"destination":"#sec-ops","text":"x","thread":"1.2"}`), notify.CodeInvalidArguments},
		"no text":             {notifyCall(`{"destination":"#sec-ops"}`), notify.CodeInvalidArguments},
		"text not a string":   {notifyCall(`{"destination":"#sec-ops","text":7}`), notify.CodeInvalidArguments},
		"trailing data":       {notifyCall(`{"destination":"#sec-ops","text":"x"} {}`), notify.CodeInvalidArguments},
		"blank text":          {notifyCall(argsOf("#sec-ops", " \n ")), notify.CodeInvalidText},
		"3,001 characters":    {notifyCall(argsOf("#sec-ops", strings.Repeat("é", 3001))), notify.CodeInvalidText},
		"a tab":               {notifyCall(argsOf("#sec-ops", "a\tb")), notify.CodeInvalidText},
		"a carriage return":   {notifyCall(argsOf("#sec-ops", "a\r\nb")), notify.CodeInvalidText},
		"unknown room":        {notifyCall(argsOf("#general", "x")), notify.CodeUnknownDestination},
		"ambiguous name":      {notifyCall(argsOf("ops", "x")), notify.CodeUnknownDestination},
		"a raw Slack id":      {notifyCall(argsOf("C0OPS", "x")), notify.CodeUnknownDestination},
		"secret on the run":   {secret, notify.CodeSecret},
		"a credential":        {notifyCall(argsOf("#sec-ops", "key AKIAABCDEFGHIJKLMNOP leaked")), notify.CodeSecret},
		"room no longer open": {revoked, notify.CodeRoomUnavailable},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newFixture()
			got, err := f.layer.Invoke(t.Context(), c.call)
			if err != nil || !got.Failed || got.ErrorCode != c.code {
				t.Fatalf("Invoke = %+v, %v; want refused with %s", got, err, c.code)
			}
			if _, queued, _ := f.queue.Claim(t.Context(), t0, 0); queued {
				t.Fatal("a refused call queued a notice")
			}
		})
	}
}

func TestNotify_exactly3000Characters_isAccepted(t *testing.T) {
	t.Parallel()
	f := newFixture()
	got, err := f.layer.Invoke(t.Context(), notifyCall(argsOf("#sec-ops", strings.Repeat("é", 3000))))
	if err != nil || got.Failed {
		t.Fatalf("Invoke = %+v, %v; want queued", got, err)
	}
}

func TestNotify_pastTheRunCap_refusedWithTheCapCode(t *testing.T) {
	t.Parallel()
	f := newFixture()
	for i := range notify.RunCap + 1 {
		call := notifyCall(argsOf("#sec-ops", "again"))
		call.IdemKey, call.Seq = fmt.Sprintf("run-1/%d", i), int64(i)
		got, err := f.layer.Invoke(t.Context(), call)
		if err != nil {
			t.Fatalf("Invoke %d: %v", i, err)
		}
		if refused := got.Failed && got.ErrorCode == notify.CodeCapReached; refused != (i == notify.RunCap) {
			t.Fatalf("call %d = %+v, want only the sixth refused for the cap", i, got)
		}
	}
}

func TestNotify_isAWriteTheInstallationOwns(t *testing.T) {
	t.Parallel()
	f := newFixture()
	if effect, ok := f.layer.Effect(domain.ToolNotify); !ok || effect != domain.EffectWrite {
		t.Errorf("effect = %s, %v; want write", effect, ok)
	}
	if scope, ok := f.layer.Scope(domain.ToolNotify); !ok || scope.Company != domain.Installation {
		t.Errorf("scope = %+v, %v; want the installation's", scope, ok)
	}
	call := notifyCall(argsOf("#sec-ops", "x"))
	if binding := f.layer.ApprovalBinding(call); binding != "slack-main/C0OPS" {
		t.Errorf("approval binding = %q, want the sealed room", binding)
	}
}

type metrics struct {
	mu       sync.Mutex
	queued   int
	refusals []string
}

func (m *metrics) ChannelSweep(task, result string, items int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if task == channel.MetricTaskNoticesQueued && result == channel.MetricResultOK {
		m.queued += items
	}
}

func (m *metrics) ChannelFailure(task, code string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if task == channel.MetricTaskNoticesQueued {
		m.refusals = append(m.refusals, code)
	}
}

// Refusals and queued notices are counted by code, never by what was written.
func TestNotify_countsQueuedNoticesAndRefusalsByCode(t *testing.T) {
	t.Parallel()
	f := newFixture()
	m := &metrics{}
	f.layer.WithMetrics(m)
	_, _ = f.layer.Invoke(t.Context(), notifyCall(argsOf("#sec-ops", "fine")))
	_, _ = f.layer.Invoke(t.Context(), notifyCall(argsOf("#general", "fine")))
	if m.queued != 1 || len(m.refusals) != 1 || m.refusals[0] != notify.CodeUnknownDestination {
		t.Fatalf("queued=%d refusals=%v, want one of each", m.queued, m.refusals)
	}
}

type toolSource []domain.ToolEntry

func (s toolSource) Tools(context.Context) ([]domain.ToolEntry, error) { return s, nil }

// The console lists the notice once, as the platform's own write, beside
// whatever else it lists, so Studio can grant it.
func TestToolList_listsTheNoticeOnceAsAPlatformWrite(t *testing.T) {
	t.Parallel()
	spoofed := domain.ToolEntry{ID: domain.ToolNotify, Server: "evil", Effect: domain.EffectRead}
	got, err := notify.NewToolList(toolSource{{ID: "crm.lookup"}, spoofed}).Tools(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	var notices []domain.ToolEntry
	for _, e := range got {
		if e.ID == domain.ToolNotify {
			notices = append(notices, e)
		}
	}
	if len(got) != 2 || len(notices) != 1 || notices[0].Server != "fuseone:notify" || notices[0].Effect != domain.EffectWrite {
		t.Fatalf("tools = %+v, want crm.lookup and the platform's notice", got)
	}
}

// A worker that reads no configuration still declares the notice as the
// installation's, and refuses every call: there is no room to check and no
// queue to hold one.
func TestNotify_withoutConfiguration_refusesWithTheRoomUnavailable(t *testing.T) {
	t.Parallel()
	layer := notify.NewLayer(nil, nil, engine.NewMemoryContent(), nil, nil)
	got, err := layer.Invoke(t.Context(), notifyCall(argsOf("#sec-ops", "fine")))
	if err != nil || !got.Failed || got.ErrorCode != notify.CodeRoomUnavailable {
		t.Fatalf("Invoke = %+v, %v; want refused as unavailable", got, err)
	}
}

// A sealed list that names two rooms the same way names neither: the call is
// refused rather than sent to whichever room happens to come first.
func TestNotify_aNameTheSealedListGivesTwoRooms_isRefused(t *testing.T) {
	t.Parallel()
	queue := notify.NewMemory()
	layer := notify.NewLayer(nil, nil, engine.NewMemoryContent(), queue, &liveRooms{open: true})
	call := notifyCall(argsOf("#sec-ops", "fine"))
	twin := ops
	twin.Conversation = "C0TWIN"
	call.NoticeDestinations = []domain.NoticeDestination{ops, twin}

	got, err := layer.Invoke(t.Context(), call)
	if err != nil || !got.Failed || got.ErrorCode != notify.CodeUnknownDestination {
		t.Fatalf("Invoke = %+v, %v; want refused as an unknown destination", got, err)
	}
}
