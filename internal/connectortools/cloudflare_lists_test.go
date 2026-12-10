package connectortools

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/fuseone/agents/internal/domain"
	"github.com/fuseone/agents/internal/engine"
)

// fakeCloudflareLists keeps entries per list id and records which list every
// write named, because which list a write reaches is what these tests assert.
type fakeCloudflareLists struct {
	byList  map[string][]CloudflareListItem
	writes  []listWrite
	deletes []listWrite
}

type listWrite struct {
	listID string
	items  []CloudflareListItem
}

func (f *fakeCloudflareLists) Items(
	_ context.Context, cfg CloudflareConfig, _ SecretValue,
) ([]CloudflareListItem, error) {
	return f.byList[cfg.ListID], nil
}

func (f *fakeCloudflareLists) AddItem(
	ctx context.Context, cfg CloudflareConfig, cred SecretValue, ip, comment string,
) (string, error) {
	return f.AddItems(ctx, cfg, cred, []CloudflareListItem{{IP: ip, Comment: comment}})
}

func (f *fakeCloudflareLists) AddItems(
	_ context.Context, cfg CloudflareConfig, _ SecretValue, items []CloudflareListItem,
) (string, error) {
	f.writes = append(f.writes, listWrite{listID: cfg.ListID, items: items})
	return "op-add", nil
}

func (f *fakeCloudflareLists) DeleteItem(
	_ context.Context, cfg CloudflareConfig, _ SecretValue, id string,
) (string, error) {
	f.deletes = append(f.deletes, listWrite{listID: cfg.ListID, items: []CloudflareListItem{{ID: id}}})
	return "op-del", nil
}

func listsLayer(t *testing.T, remote *fakeCloudflareLists, instance Instance) *Layer {
	t.Helper()
	layer := New(nil, nil, engine.NewMemoryContent(), nil).
		WithCloudflare(NewCloudflareBlocker(remote).withNow(func() time.Time {
			return time.Date(2026, 12, 10, 14, 0, 0, 0, time.UTC)
		}))
	instance.Token = "CANARY-cf-token"
	if err := layer.SetInstances([]Instance{instance}); err != nil {
		t.Fatalf("SetInstances: %v", err)
	}
	return layer
}

func partnersLayer(t *testing.T, remote *fakeCloudflareLists) *Layer {
	t.Helper()
	return listsLayer(t, remote, cloudflareWithLists(partnersList, exceptionsList))
}

func allowCall(args string) engine.Call {
	return engine.Call{
		Tool: "cloudflare.edge.allow_ips", RunID: "run-1", Seq: 4,
		Args: []byte(args), DecidedBy: "usr_ana",
	}
}

func invokeOK(t *testing.T, layer *Layer, call engine.Call) map[string]any {
	t.Helper()
	result, err := layer.Invoke(t.Context(), call)
	if err != nil || result.Failed {
		t.Fatalf("Invoke %s = %+v, %v", call.Tool, result, err)
	}
	return resultBody(t, layer, result)
}

func invokeCode(t *testing.T, layer *Layer, call engine.Call) string {
	t.Helper()
	result, err := layer.Invoke(t.Context(), call)
	if err != nil {
		t.Fatalf("Invoke %s: %v", call.Tool, err)
	}
	if !result.Failed {
		t.Fatalf("Invoke %s succeeded, want a refusal", call.Tool)
	}
	return result.ErrorCode
}

/*
A partner's CSV goes in as one write to the allow list, addresses and ranges
together, each in its canonical form, under a comment the expiry job does not
match: these entries stay until somebody decides otherwise.
*/
func TestAllowIPs_addressesAndRanges_goInOneWriteToTheAllowList(t *testing.T) {
	t.Parallel()
	remote := &fakeCloudflareLists{}
	layer := partnersLayer(t, remote)

	body := invokeOK(t, layer, allowCall(
		`{"list":"partners","entries":["198.51.100.7","203.0.113.9/24","2001:db8:5::/48","192.0.2.44/32"],"reason":"partner onboarding"}`))

	if len(remote.writes) != 1 || remote.writes[0].listID != partnersList.ListID {
		t.Fatalf("writes = %+v, want one write to the partners list", remote.writes)
	}
	var got []string
	for _, item := range remote.writes[0].items {
		got = append(got, item.IP)
		if !strings.HasPrefix(item.Comment, "fuseone:allow:2026-12-10T14:00:00Z") ||
			strings.HasPrefix(item.Comment, cloudflareCommentPrefix) {
			t.Errorf("comment = %q, want the allow prefix and never the expiring one", item.Comment)
		}
	}
	want := []string{"198.51.100.7", "203.0.113.0/24", "2001:db8:5::/48", "192.0.2.44"}
	if !slices.Equal(got, want) {
		t.Fatalf("entries = %v, want %v", got, want)
	}
	if fmt.Sprint(body["added"]) != fmt.Sprint(want) {
		t.Errorf("result added = %v, want %v", body["added"], want)
	}
}

// No count limit: a CSV of thousands is one request, because Cloudflare
// accepts one pending bulk operation per account and a second chunk would be
// refused while the first is still applying.
func TestAllowIPs_aLargeBatch_isOneRequest(t *testing.T) {
	t.Parallel()
	remote := &fakeCloudflareLists{}
	layer := partnersLayer(t, remote)
	entries := make([]string, 0, 3000)
	for i := range 3000 {
		entries = append(entries, fmt.Sprintf(`"%d.%d.%d.1"`, 11+i/65536, (i/256)%256, i%256))
	}

	invokeOK(t, layer, allowCall(`{"list":"partners","entries":[`+strings.Join(entries, ",")+`]}`))

	if len(remote.writes) != 1 || len(remote.writes[0].items) != 3000 {
		t.Fatalf("writes = %d, want one request with all 3000 entries", len(remote.writes))
	}
}

// One bad entry refuses the batch before anything is written: what a person
// approved is exactly what goes in, or nothing does.
func TestAllowIPs_oneRefusedEntry_writesNothing(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct{ entry, code string }{
		"private address":          {"10.1.2.3", CodeConnectorGuardRefused},
		"loopback":                 {"127.0.0.1", CodeConnectorGuardRefused},
		"a range over private":     {"192.168.0.0/16", CodeConnectorGuardRefused},
		"a range inside private":   {"10.20.0.0/16", CodeConnectorGuardRefused},
		"ipv6 unique local range":  {"fd00:1::/32", CodeConnectorGuardRefused},
		"wider than the minimum":   {"8.0.0.0/15", CodeConnectorGuardRefused},
		"the whole internet":       {"0.0.0.0/0", CodeConnectorGuardRefused},
		"ipv6 wider than minimum":  {"2001:db8::/31", CodeConnectorGuardRefused},
		"a hostname":               {"partner.example.com", CodeConnectorBadArguments},
		"junk":                     {"198.51.100.7, 198.51.100.8", CodeConnectorBadArguments},
		"an ipv4-mapped ipv6 form": {"::ffff:198.51.100.0/120", CodeConnectorBadArguments},
	} {
		remote := &fakeCloudflareLists{}
		layer := partnersLayer(t, remote)
		code := invokeCode(t, layer, allowCall(`{"list":"partners","entries":["198.51.100.7","`+tc.entry+`"]}`))
		if code != tc.code || len(remote.writes) != 0 {
			t.Errorf("%s: code = %q with %d writes, want %q and nothing written", name, code, len(remote.writes), tc.code)
		}
	}
}

// The minimum width is the list's to say.
func TestAllowIPs_theListsOwnMinimum_bounds(t *testing.T) {
	t.Parallel()
	narrow := CloudflareList{Name: "partners", ListID: "aaaa1111", Role: CloudflareRoleAllow, MinPrefixV4: 24}
	remote := &fakeCloudflareLists{}
	layer := listsLayer(t, remote, cloudflareWithLists(narrow))

	if code := invokeCode(t, layer, allowCall(`{"list":"partners","entries":["203.0.112.0/22"]}`)); code != CodeConnectorGuardRefused {
		t.Fatalf("a /22 under a /24 minimum = %q, want refused", code)
	}
	invokeOK(t, layer, allowCall(`{"list":"partners","entries":["203.0.113.0/24"]}`))
}

// What the list already covers is skipped, and a batch that adds nothing
// writes nothing.
func TestAllowIPs_entriesAlreadyCovered_areSkipped(t *testing.T) {
	t.Parallel()
	remote := &fakeCloudflareLists{byList: map[string][]CloudflareListItem{
		partnersList.ListID: {{ID: "p1", IP: "203.0.113.0/24"}, {ID: "p2", IP: "198.51.100.7"}},
	}}
	layer := partnersLayer(t, remote)

	body := invokeOK(t, layer, allowCall(`{"list":"partners","entries":["203.0.113.50","198.51.100.7","198.51.100.7","192.0.2.1"]}`))

	if len(remote.writes) != 1 || len(remote.writes[0].items) != 1 || remote.writes[0].items[0].IP != "192.0.2.1" {
		t.Fatalf("writes = %+v, want only the uncovered address once", remote.writes)
	}
	if fmt.Sprint(body["alreadyPresent"]) != "[203.0.113.50 198.51.100.7]" {
		t.Errorf("alreadyPresent = %v", body["alreadyPresent"])
	}

	remote.writes = nil
	invokeOK(t, layer, allowCall(`{"list":"partners","entries":["198.51.100.7"]}`))
	if len(remote.writes) != 0 {
		t.Fatalf("writes = %+v, want nothing written when everything is present", remote.writes)
	}
}

// Only an allow list is written. The block list and a reference list are not
// reachable through this tool by any name.
func TestAllowIPs_onlyAnAllowList_isWritten(t *testing.T) {
	t.Parallel()
	for _, list := range []string{"exceptions", "block", "nowhere", ""} {
		remote := &fakeCloudflareLists{}
		layer := partnersLayer(t, remote)
		code := invokeCode(t, layer, allowCall(`{"list":"`+list+`","entries":["198.51.100.7"]}`))
		if code != CodeConnectorBadArguments || len(remote.writes) != 0 {
			t.Errorf("list %q: code = %q with %d writes, want bad arguments and nothing written", list, code, len(remote.writes))
		}
	}
}

// Opening access carries a decision's identity — a click or a standing
// approval — as removing a block does. A policy allow alone does not run it.
func TestAllowIPs_withoutADecidedIdentity_isRefused(t *testing.T) {
	t.Parallel()
	remote := &fakeCloudflareLists{}
	layer := partnersLayer(t, remote)
	call := allowCall(`{"list":"partners","entries":["198.51.100.7"]}`)
	call.DecidedBy = ""

	if code := invokeCode(t, layer, call); code != CodeConnectorNeedsDecision || len(remote.writes) != 0 {
		t.Fatalf("code = %q with %d writes, want a decision required", code, len(remote.writes))
	}
}

func removeCall(args string) engine.Call {
	return engine.Call{Tool: "cloudflare.edge.remove_allowed", RunID: "run-1", Seq: 5, Args: []byte(args)}
}

// Removal takes out only what the connector added; a person's entry stays.
func TestRemoveAllowed_onlyTheConnectorsOwnEntries(t *testing.T) {
	t.Parallel()
	remote := &fakeCloudflareLists{byList: map[string][]CloudflareListItem{
		partnersList.ListID: {
			{ID: "mine", IP: "203.0.113.0/24", Comment: "fuseone:allow:2026-12-01T00:00:00Z onboarding"},
			{ID: "theirs", IP: "198.51.100.7", Comment: "added by hand"},
		},
	}}
	layer := partnersLayer(t, remote)

	invokeOK(t, layer, removeCall(`{"list":"partners","entry":"203.0.113.9/24"}`))
	if len(remote.deletes) != 1 || remote.deletes[0].items[0].ID != "mine" ||
		remote.deletes[0].listID != partnersList.ListID {
		t.Fatalf("deletes = %+v, want the connector's own entry from the partners list", remote.deletes)
	}

	if code := invokeCode(t, layer, removeCall(`{"list":"partners","entry":"198.51.100.7"}`)); code != CodeConnectorGuardRefused {
		t.Fatalf("a hand-added entry = %q, want refused", code)
	}
	body := invokeOK(t, layer, removeCall(`{"list":"partners","entry":"192.0.2.1"}`))
	if body["alreadyAbsent"] != true {
		t.Errorf("an absent entry = %v, want success saying so", body)
	}
	if code := invokeCode(t, layer, removeCall(`{"list":"exceptions","entry":"192.0.2.1"}`)); code != CodeConnectorBadArguments {
		t.Errorf("a reference list = %q, want bad arguments", code)
	}
}

// list_entries reads the list it names, and its comments are remote text.
func TestListEntries_readsTheNamedList(t *testing.T) {
	t.Parallel()
	remote := &fakeCloudflareLists{byList: map[string][]CloudflareListItem{
		exceptionsList.ListID: {{ID: "e1", IP: "192.0.2.0/24", Comment: "vendor scanner"}},
	}}
	layer := partnersLayer(t, remote)

	result, err := layer.Invoke(t.Context(), engine.Call{
		Tool: "cloudflare.edge.list_entries", RunID: "run-1", Seq: 2, Args: []byte(`{"list":"exceptions"}`),
	})
	if err != nil || result.Failed {
		t.Fatalf("Invoke = %+v, %v", result, err)
	}
	body := resultBody(t, layer, result)
	if !strings.Contains(fmt.Sprint(body["entries"]), "192.0.2.0/24") {
		t.Fatalf("entries = %v, want the exceptions list's entries", body["entries"])
	}
	if !result.Labels.Has(domain.LabelUntrusted) {
		t.Error("list_entries echoes comments without the untrusted label")
	}
}

// check_ip answers which lists hold an address, a covering range included,
// the block list among them.
func TestCheckIP_findsEveryListThatCoversTheAddress(t *testing.T) {
	t.Parallel()
	blockID := validCloudflareInstance().Cloudflare.ListID
	remote := &fakeCloudflareLists{byList: map[string][]CloudflareListItem{
		blockID:               {{ID: "b1", IP: "198.51.100.7", Comment: "fuseone:auto:x"}},
		exceptionsList.ListID: {{ID: "e1", IP: "198.51.100.0/24", Comment: "vendor"}},
		partnersList.ListID:   {{ID: "p1", IP: "203.0.113.0/24"}},
	}}
	layer := partnersLayer(t, remote)

	result, err := layer.Invoke(t.Context(), engine.Call{
		Tool: "cloudflare.edge.check_ip", RunID: "run-1", Seq: 2, Args: []byte(`{"ip":"198.51.100.7"}`),
	})
	if err != nil || result.Failed {
		t.Fatalf("Invoke = %+v, %v", result, err)
	}
	matches := fmt.Sprint(resultBody(t, layer, result)["matches"])
	for _, want := range []string{"list:block", "list:exceptions", "198.51.100.0/24"} {
		if !strings.Contains(matches, want) {
			t.Errorf("matches = %s, want %q", matches, want)
		}
	}
	if strings.Contains(matches, "list:partners") {
		t.Errorf("matches = %s, want the partners list absent", matches)
	}
	if !result.Labels.Has(domain.LabelUntrusted) {
		t.Error("check_ip echoes comments without the untrusted label")
	}
}
