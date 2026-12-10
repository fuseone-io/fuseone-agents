package connectortools

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/fuseone/agents/internal/domain"
	"github.com/fuseone/agents/internal/engine"
	"github.com/fuseone/agents/internal/settings"
)

// The size an instance reads is the operator's to say, up to what Cloudflare
// holds on its largest plan; zero keeps the ten thousand it always read.
func TestValidateCloudflareConfig_maxEntries_boundedByWhatCloudflareHolds(t *testing.T) {
	t.Parallel()
	for maxEntries, valid := range map[int]bool{0: true, 1: true, 500000: true, -1: false, 500001: false} {
		instance := cloudflareWithLists(partnersList)
		instance.Cloudflare.MaxEntries = maxEntries
		if err := ValidateInstanceConfig(instance); (err == nil) != valid {
			t.Errorf("maxEntries %d: err = %v, want valid %v", maxEntries, err, valid)
		}
	}
}

func TestSettingValue_cloudflareMaxEntries_roundTrip(t *testing.T) {
	t.Parallel()
	want := cloudflareWithLists(partnersList)
	want.Cloudflare.MaxEntries = 250000
	value, err := SettingValue(want)
	if err != nil {
		t.Fatalf("SettingValue: %v", err)
	}
	got, err := SettingInstance(settings.Setting{Name: want.Name, Value: value, Enabled: true})
	if err != nil || got.Cloudflare.MaxEntries != 250000 {
		t.Fatalf("round trip = %d, %v; want 250000", got.Cloudflare.MaxEntries, err)
	}
}

// A list that pages past the instance's size is refused by name, never read
// in part: a partial read would call an entry absent that is there.
func TestHTTPCloudflareClient_items_pastMaxEntries_isTooLarge(t *testing.T) {
	t.Parallel()
	for maxEntries, pages := range map[int]int{0: 20, 1000: 2, 1001: 3} {
		requests := 0
		server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			requests++
			fmt.Fprint(w, `{"success":true,"result":[{"id":"x","ip":"45.10.20.7"}],"result_info":{"cursors":{"after":"more"}}}`)
		}))
		cfg := cloudflareTestConfig(server.URL)
		cfg.MaxEntries = maxEntries
		_, err := NewHTTPCloudflareClient(server.Client()).Items(t.Context(), cfg, SecretValue{value: "t"})
		server.Close()
		if !errors.Is(err, errCloudflareListTooLarge) || requests != pages {
			t.Errorf("maxEntries %d: %d requests, err %v; want %d and too large", maxEntries, requests, err, pages)
		}
	}
}

// The cursor is Cloudflare's opaque text and may come back through a model:
// it travels as one query value, whatever it holds.
func TestHTTPCloudflareClient_itemsPage_sendsTheCursorAsOneValue(t *testing.T) {
	t.Parallel()
	var cursor, perPage string
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cursor, perPage = r.URL.Query().Get("cursor"), r.URL.Query().Get("per_page")
		fmt.Fprint(w, `{"success":true,"result":[{"id":"x","ip":"45.10.20.7"}],"result_info":{"cursors":{"after":"next"}}}`)
	}))
	defer server.Close()

	items, next, err := NewHTTPCloudflareClient(server.Client()).ItemsPage(t.Context(),
		cloudflareTestConfig(server.URL), SecretValue{value: "t"}, "a+b&per_page=1")
	if err != nil || len(items) != 1 || next != "next" {
		t.Fatalf("ItemsPage = %v, %q, %v", items, next, err)
	}
	if cursor != "a+b&per_page=1" || perPage != "500" {
		t.Fatalf("cursor %q per_page %q, want the cursor intact and the page size untouched", cursor, perPage)
	}
}

// A list past the size answers with its own code, so the operator knows to
// raise maxEntries rather than chase a network failure.
func TestAllowIPs_aListPastItsSize_isRefusedByName(t *testing.T) {
	t.Parallel()
	remote := &fakeCloudflareLists{oversized: map[string]bool{partnersList.ListID: true}}
	layer := partnersLayer(t, remote)

	code := invokeCode(t, layer, allowCall(`{"list":"partners","entries":["45.10.20.7"]}`))

	if code != CodeConnectorListTooLarge || len(remote.writes) != 0 {
		t.Fatalf("code = %q with %d writes, want list too large and nothing written", code, len(remote.writes))
	}
}

// A batch that would grow the list past the instance's size is refused
// before it is written; one that fills it exactly goes in.
func TestAllowIPs_aBatchPastTheListsSize_writesNothing(t *testing.T) {
	t.Parallel()
	instance := cloudflareWithLists(partnersList)
	instance.Cloudflare.MaxEntries = 3
	remote := &fakeCloudflareLists{byList: map[string][]CloudflareListItem{
		partnersList.ListID: {{ID: "p1", IP: "45.10.20.1"}, {ID: "p2", IP: "45.10.20.2"}},
	}}
	layer := listsLayer(t, remote, instance)

	code := invokeCode(t, layer, allowCall(`{"list":"partners","entries":["45.10.20.3","45.10.20.4","45.10.20.1"]}`))
	if code != CodeConnectorListTooLarge || len(remote.writes) != 0 {
		t.Fatalf("code = %q with %d writes, want list too large and nothing written", code, len(remote.writes))
	}
	invokeOK(t, layer, allowCall(`{"list":"partners","entries":["45.10.20.3","45.10.20.1"]}`))
}

func readCall(tool, args string) engine.Call {
	return engine.Call{Tool: domain.ToolID("cloudflare.edge." + tool), RunID: "run-1", Seq: 2, Args: []byte(args)}
}

// list_entries answers one page and the cursor to the next, so a list of
// any size is read without one result holding all of it.
func TestListEntries_pagesThroughTheCursor(t *testing.T) {
	t.Parallel()
	remote := &fakeCloudflareLists{pageSize: 2, byList: map[string][]CloudflareListItem{
		exceptionsList.ListID: {{IP: "45.10.20.1"}, {IP: "45.10.20.2"}, {IP: "45.10.20.3"}},
	}}
	layer := partnersLayer(t, remote)

	first := invokeOK(t, layer, readCall("list_entries", `{"list":"exceptions"}`))
	if !strings.Contains(fmt.Sprint(first["entries"]), "45.10.20.2") || first["nextCursor"] != "2" {
		t.Fatalf("first page = %v, want two entries and a cursor", first)
	}
	last := invokeOK(t, layer, readCall("list_entries", `{"list":"exceptions","cursor":"2"}`))
	if !strings.Contains(fmt.Sprint(last["entries"]), "45.10.20.3") || last["nextCursor"] != nil {
		t.Fatalf("last page = %v, want the third entry and no cursor", last)
	}
	long := `{"list":"exceptions","cursor":"` + strings.Repeat("c", maxCloudflareCursorBytes+1) + `"}`
	if code := invokeCode(t, layer, readCall("list_entries", long)); code != CodeConnectorBadArguments {
		t.Fatalf("an oversized cursor = %q, want bad arguments", code)
	}
}

// check_ip may name one list, the block list included; it then reads only
// that one.
func TestCheckIP_aNamedList_isTheOnlyOneRead(t *testing.T) {
	t.Parallel()
	blockID := validCloudflareInstance().Cloudflare.ListID
	remote := &fakeCloudflareLists{
		byList: map[string][]CloudflareListItem{
			blockID:               {{IP: "45.10.20.7"}},
			exceptionsList.ListID: {{IP: "45.10.20.0/24"}},
		},
		oversized: map[string]bool{partnersList.ListID: true},
	}
	layer := partnersLayer(t, remote)

	for list, want := range map[string]string{"exceptions": "list:exceptions", "block": "list:block"} {
		body := invokeOK(t, layer, readCall("check_ip", `{"ip":"45.10.20.7","list":"`+list+`"}`))
		if matches := fmt.Sprint(body["matches"]); !strings.Contains(matches, want) || strings.Count(matches, "list:") != 1 {
			t.Errorf("list %s: matches = %s, want only %s", list, matches, want)
		}
	}
	if code := invokeCode(t, layer, readCall("check_ip", `{"ip":"45.10.20.7","list":"nope"}`)); code != CodeConnectorBadArguments {
		t.Errorf("an unknown list = %q, want bad arguments", code)
	}
	if code := invokeCode(t, layer, readCall("check_ip", `{"ip":"45.10.20.7"}`)); code != CodeConnectorListTooLarge {
		t.Errorf("every list with one past its size = %q, want list too large", code)
	}
}
