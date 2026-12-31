package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"testing"

	"github.com/fuseone/agents/internal/auth"
	"github.com/fuseone/agents/internal/channel"
	"github.com/fuseone/agents/internal/domain"
	"github.com/fuseone/agents/internal/httpapi"
	"github.com/fuseone/agents/internal/ledger"
	"github.com/fuseone/agents/internal/settings"
	"github.com/fuseone/agents/internal/testdb"
	"github.com/fuseone/agents/internal/vault"
)

/*
Who may ask in a conversation, from the request to the rows, through the same
composition serve uses (NT-026). The area's administrator names a person of the
area and the save keeps them; naming a person of a sibling area is refused; the
area's curator is offered the area's person and not the sibling's; a sibling's
curator is not answered at all.
*/
func TestConversationAskers_throughServesWiring_judgeTheSaveAndAnswerOnlyTheArea(t *testing.T) {
	pool := testdb.Pool(t)
	clean := `delete from settings where kind = 'channel_identity'; delete from settings where kind in ('channel_conversation', 'channel')`
	if _, err := pool.Exec(t.Context(), clean); err != nil {
		t.Fatalf("clean: %v", err)
	}
	t.Cleanup(func() { _, _ = pool.Exec(context.WithoutCancel(t.Context()), clean) })
	v, err := vault.New(make([]byte, 32), "test")
	if err != nil {
		t.Fatalf("vault: %v", err)
	}
	api, _ := withConversations(httpapi.NewServer(ledger.NewMemory(), "test"), pool, settings.NewStore(pool, v), askersDrivers{})
	w := &readBackWorld{route: apiHandlerFor(api)}
	people := auth.NewPostgres(pool)
	inside := personWith(t, people, "journey-asker-cx", domain.Grant{Scope: journeyCX, Role: domain.RoleAuthor})
	sibling := personWith(t, people, "journey-asker-ops", domain.Grant{Scope: journeyOps, Role: domain.RoleAuthor})

	const conn = "/admin/channels/cx-askers-slack"
	if got := w.call(t, etagCall{method: http.MethodPut, path: conn, at: journeyCX, body: map[string]any{
		"scopeKind": "area", "company": "acme", "area": "cx", "kind": "slack", "token": "xoxb-cx",
	}}); got.Code != http.StatusNoContent {
		t.Fatalf("PUT the connection = %d: %s", got.Code, got.Body)
	}
	room := func(askers ...string) etagCall {
		return etagCall{method: http.MethodPut, path: conn + "/conversations/C-cx", at: journeyCX,
			body: map[string]any{"company": "acme", "area": "cx", "askers": askers}}
	}
	if got := w.call(t, room(inside)); got.Code != http.StatusNoContent {
		t.Fatalf("name the area's person = %d: %s", got.Code, got.Body)
	}
	if got := w.call(t, room(inside, sibling)); got.Code != http.StatusBadRequest {
		t.Errorf("name a sibling area's person = %d: %s; want 400", got.Code, got.Body)
	}
	if got := storedAskers(t, w, conn); !slices.Equal(got, []string{inside}) {
		t.Errorf("stored askers = %v, want only the area's person", got)
	}

	const picker = "/admin/conversation-askers?company=acme&area=cx"
	offered := w.call(t, etagCall{method: http.MethodGet, path: picker, at: journeyCX, role: domain.RoleCurator})
	var answer struct{ Items []struct{ ID string } }
	_ = json.Unmarshal(offered.Body.Bytes(), &answer)
	ids := make([]string, 0, len(answer.Items))
	for _, item := range answer.Items {
		ids = append(ids, item.ID)
	}
	if offered.Code != http.StatusOK || !slices.Contains(ids, inside) || slices.Contains(ids, sibling) {
		t.Errorf("the area's curator was offered %d %v: %s; want the area's person only", offered.Code, ids, offered.Body)
	}
	if got := w.call(t, etagCall{method: http.MethodGet, path: picker, at: journeyOps, role: domain.RoleCurator}); got.Code != http.StatusForbidden {
		t.Errorf("a sibling's curator = %d: %s; want 403", got.Code, got.Body)
	}
}

func storedAskers(t *testing.T, w *readBackWorld, conn string) []string {
	t.Helper()
	read := w.call(t, etagCall{method: http.MethodGet, path: conn, at: journeyCX})
	var got struct {
		Conversations []struct {
			ID     string
			Askers []string
		}
	}
	if err := json.Unmarshal(read.Body.Bytes(), &got); err != nil || read.Code != http.StatusOK {
		t.Fatalf("GET the connection = %d, %v: %s", read.Code, err, read.Body)
	}
	for _, c := range got.Conversations {
		if c.ID == "C-cx" {
			return c.Askers
		}
	}
	t.Fatalf("C-cx not listed: %s", read.Body)
	return nil
}

// askersDrivers knows Slack and posts nothing: these requests never announce.
type askersDrivers struct{ readBackDrivers }

func (askersDrivers) PostIf(
	context.Context, channel.Conversation, channel.Message, func(settings.ScopeKind, domain.Scope) error,
) (string, error) {
	return "", errors.New("this journey does not post")
}
