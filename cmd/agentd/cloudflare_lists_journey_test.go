package main

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/fuseone/agents/internal/testdb"
)

/*
An administrator gives a Cloudflare instance an allow list through the API,
and a later save that does not mention lists — the console of today sends only
the block list's fields — keeps it. An empty set removes it.
*/
func TestCloudflareLists_throughTheAPI_survivePartialSavesAndCanBeRemoved(t *testing.T) {
	pool := testdb.Pool(t)
	w := readBackWorldOn(t, pool)
	const path = "/admin/integrations/connectors/instances/cf-lists?scopeKind=installation"
	t.Cleanup(func() {
		_, _ = pool.Exec(t.Context(), `delete from settings where kind = 'connector_instance' and name = 'cf-lists'`)
	})
	body := func(lists any) map[string]any {
		cloudflare := map[string]any{"accountId": "acct1234", "listId": "block5678"}
		if lists != nil {
			cloudflare["lists"] = lists
		}
		return map[string]any{
			"connector": "cloudflare", "scopeKind": "installation", "token": "cf-token",
			"cloudflare": cloudflare,
		}
	}
	partners := []map[string]any{{"name": "partners", "listId": "allow9999", "role": "allow", "minPrefixV4": 22}}

	etag := put(t, w, path, "", body(partners))
	if got := readLists(t, w, path); got != `[{"listId":"allow9999","minPrefixV4":22,"name":"partners","role":"allow"}]` {
		t.Fatalf("lists after the first save = %s", got)
	}

	etag = put(t, w, path, etag, body(nil))
	if got := readLists(t, w, path); got != `[{"listId":"allow9999","minPrefixV4":22,"name":"partners","role":"allow"}]` {
		t.Fatalf("lists after a save that named none = %s, want them kept", got)
	}

	put(t, w, path, etag, body([]any{}))
	if got := readLists(t, w, path); got != "null" {
		t.Fatalf("lists after an empty set = %s, want none", got)
	}
}

func put(t *testing.T, w *readBackWorld, path, etag string, body any) string {
	t.Helper()
	call := etagCall{method: http.MethodPut, path: path, body: body}
	if etag != "" {
		call.ifMatch = []string{etag}
	}
	got := w.call(t, call)
	if got.Code != http.StatusNoContent {
		t.Fatalf("PUT = %d: %s", got.Code, got.Body)
	}
	return got.Header().Get("ETag")
}

func readLists(t *testing.T, w *readBackWorld, path string) string {
	t.Helper()
	return readCloudflareField(t, w, path, "lists")
}

func readCloudflareField(t *testing.T, w *readBackWorld, path, field string) string {
	t.Helper()
	got := w.call(t, etagCall{method: http.MethodGet, path: path})
	if got.Code != http.StatusOK {
		t.Fatalf("GET = %d: %s", got.Code, got.Body)
	}
	var read struct {
		Cloudflare map[string]json.RawMessage `json:"cloudflare"`
	}
	if err := json.Unmarshal(got.Body.Bytes(), &read); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(read.Cloudflare[field]) == 0 {
		return "null"
	}
	return string(read.Cloudflare[field])
}

/*
The list size travels the same road: set through the API, kept by a save that
does not name it, and refused past what Cloudflare holds in one list.
*/
func TestCloudflareMaxEntries_throughTheAPI_isKeptAndBounded(t *testing.T) {
	pool := testdb.Pool(t)
	w := readBackWorldOn(t, pool)
	const path = "/admin/integrations/connectors/instances/cf-size?scopeKind=installation"
	t.Cleanup(func() {
		_, _ = pool.Exec(t.Context(), `delete from settings where kind = 'connector_instance' and name = 'cf-size'`)
	})
	body := func(maxEntries any) map[string]any {
		cloudflare := map[string]any{"accountId": "acct1234", "listId": "block5678"}
		if maxEntries != nil {
			cloudflare["maxEntries"] = maxEntries
		}
		return map[string]any{
			"connector": "cloudflare", "scopeKind": "installation", "token": "cf-token",
			"cloudflare": cloudflare,
		}
	}

	etag := put(t, w, path, "", body(250000))
	if got := readCloudflareField(t, w, path, "maxEntries"); got != "250000" {
		t.Fatalf("maxEntries after the first save = %s", got)
	}
	etag = put(t, w, path, etag, body(nil))
	if got := readCloudflareField(t, w, path, "maxEntries"); got != "250000" {
		t.Fatalf("maxEntries after a save that named none = %s, want it kept", got)
	}
	got := w.call(t, etagCall{method: http.MethodPut, path: path, body: body(500001), ifMatch: []string{etag}})
	if got.Code != http.StatusBadRequest {
		t.Fatalf("PUT past 500000 = %d: %s, want 400", got.Code, got.Body)
	}
}
