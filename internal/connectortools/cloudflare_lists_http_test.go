package connectortools

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

// A batch is one POST of every item, to the list the config names.
func TestHTTPCloudflareClient_addItems_sendsTheWholeBatchInOneRequest(t *testing.T) {
	t.Parallel()
	var path string
	var sent []map[string]string
	requests := 0
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		path = r.URL.Path
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &sent)
		fmt.Fprint(w, `{"success":true,"result":{"operation_id":"op-batch"}}`)
	}))
	defer server.Close()

	cfg := cloudflareTestConfig(server.URL).forList("allow9999")
	op, err := NewHTTPCloudflareClient(server.Client()).AddItems(t.Context(), cfg,
		SecretValue{value: "CANARY-token"}, []CloudflareListItem{
			{IP: "198.51.100.7", Comment: "fuseone:allow:x"},
			{IP: "203.0.113.0/24", Comment: "fuseone:allow:x"},
		})
	if err != nil || op != "op-batch" {
		t.Fatalf("AddItems = %q, %v", op, err)
	}
	if requests != 1 || path != "/client/v4/accounts/acct1234/rules/lists/allow9999/items" {
		t.Fatalf("%d requests to %s, want one to the allow list", requests, path)
	}
	if len(sent) != 2 || sent[1]["ip"] != "203.0.113.0/24" || sent[0]["comment"] != "fuseone:allow:x" {
		t.Fatalf("body = %+v, want both items with their comments", sent)
	}
}

// Reads ask for Cloudflare's largest page, so the page bound covers a list of
// ten thousand entries — an allow list fed by partner CSVs grows past what a
// block list ever held.
func TestHTTPCloudflareClient_items_asksForTheLargestPage(t *testing.T) {
	t.Parallel()
	perPage := ""
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		perPage = r.URL.Query().Get("per_page")
		fmt.Fprint(w, `{"success":true,"result":[],"result_info":{"cursors":{"after":""}}}`)
	}))
	defer server.Close()

	if _, err := NewHTTPCloudflareClient(server.Client()).Items(t.Context(),
		cloudflareTestConfig(server.URL), SecretValue{value: "t"}); err != nil {
		t.Fatalf("Items: %v", err)
	}
	if perPage != "500" {
		t.Fatalf("per_page = %q, want 500", perPage)
	}
}
