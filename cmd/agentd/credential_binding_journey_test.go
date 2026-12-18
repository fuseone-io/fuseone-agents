package main

import (
	"net/http"
	"testing"
)

/*
From the real entry: a credential left out of a PUT is kept only while what it
was given for stays the same. Each resource is stored with its secret, then its
binding is moved without the secret (400), with it (204), and back without it
(400), so no layer between the request and the store drops the rule.
*/
func TestCredentialBinding_movedThroughTheAPI_needsTheCredentialBothWays(t *testing.T) {
	moves := map[string]func(map[string]any){
		"tool server":    func(b map[string]any) { b["url"] = "https://mcp.other.example.com/a" },
		"model provider": func(b map[string]any) { b["baseUrl"] = "https://llm.other.example.com/v1" },
		"connector instance": func(b map[string]any) {
			b["vault"] = map[string]any{"address": "https://vault.other.example.com", "mount": "kv", "allowedPathPrefixes": []string{"apps/"}}
		},
	}
	w := newReadBackWorld(t)
	for _, r := range managedResources() {
		move, ok := moves[r.name]
		if !ok {
			continue
		}
		t.Run(r.name, func(t *testing.T) {
			stored(t, w, r, "BINDING-SECRET-ONE")
			put := func(body map[string]any) *http.Response {
				return w.call(t, etagCall{method: http.MethodPut, path: r.path, body: body}).Result()
			}
			moved := r.body("")
			move(moved)
			if code := put(moved).StatusCode; code != http.StatusBadRequest {
				t.Fatalf("moved without the secret = %d, want 400", code)
			}
			withSecret := r.body("BINDING-SECRET-TWO")
			move(withSecret)
			if code := put(withSecret).StatusCode; code != http.StatusNoContent {
				t.Fatalf("moved with the secret = %d, want 204", code)
			}
			if code := put(r.body("")).StatusCode; code != http.StatusBadRequest {
				t.Fatalf("moved back without the secret = %d, want 400", code)
			}
		})
	}
	if len(moves) != 3 {
		t.Fatal("a resource lost its move")
	}
}
