package connectortools

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/fuseone/agents/internal/domain"
	"github.com/fuseone/agents/internal/engine"
	"github.com/fuseone/agents/internal/settings"
)

/*
Extra lists on a Cloudflare instance.

The block list stays what it was: listId, its three tools, its guards. An
instance may also name further lists, each with a role — allow, where the
connector adds what a person approved, or reference, which it only reads.
Nothing about an instance that names none may change, and the tests below
anchor that before anything new is asserted.
*/

func cloudflareWithLists(lists ...CloudflareList) Instance {
	instance := validCloudflareInstance()
	instance.Cloudflare.Lists = lists
	return instance
}

var (
	partnersList   = CloudflareList{Name: "partners", ListID: "aaaa1111", Role: CloudflareRoleAllow}
	exceptionsList = CloudflareList{Name: "exceptions", ListID: "bbbb2222", Role: CloudflareRoleReference}
)

func TestValidateCloudflareLists_acceptsAllowAndReference(t *testing.T) {
	t.Parallel()
	if err := ValidateInstanceConfig(cloudflareWithLists(partnersList, exceptionsList)); err != nil {
		t.Fatalf("ValidateInstanceConfig: %v", err)
	}
}

func TestValidateCloudflareLists_refusesWhatWouldBlurTheLists(t *testing.T) {
	t.Parallel()
	blockID := validCloudflareInstance().Cloudflare.ListID
	for name, lists := range map[string][]CloudflareList{
		// The allow list writing into the list a firewall rule blocks with
		// would block every partner it was meant to admit.
		"the block list's id":  {{Name: "partners", ListID: blockID, Role: CloudflareRoleAllow}},
		"one id twice":         {partnersList, {Name: "other", ListID: partnersList.ListID, Role: CloudflareRoleReference}},
		"one name twice":       {partnersList, {Name: "partners", ListID: "cccc3333", Role: CloudflareRoleReference}},
		"the reserved name":    {{Name: "block", ListID: "cccc3333", Role: CloudflareRoleReference}},
		"an invalid name":      {{Name: "Partners List", ListID: "cccc3333", Role: CloudflareRoleAllow}},
		"an invalid id":        {{Name: "partners", ListID: "../x", Role: CloudflareRoleAllow}},
		"an unknown role":      {{Name: "partners", ListID: "cccc3333", Role: "block"}},
		"no role":              {{Name: "partners", ListID: "cccc3333"}},
		"an ipv4 prefix > 32":  {{Name: "partners", ListID: "cccc3333", Role: CloudflareRoleAllow, MinPrefixV4: 33}},
		"an ipv6 prefix > 128": {{Name: "partners", ListID: "cccc3333", Role: CloudflareRoleAllow, MinPrefixV6: 129}},
		"a negative prefix":    {{Name: "partners", ListID: "cccc3333", Role: CloudflareRoleAllow, MinPrefixV4: -1}},
	} {
		if err := ValidateInstanceConfig(cloudflareWithLists(lists...)); err == nil {
			t.Errorf("%s: accepted, want refused", name)
		}
	}
}

// The compatibility anchor: an instance without lists is stored byte for
// byte as before, so a binary that never heard of lists reads it unchanged.
func TestSettingValue_cloudflareWithoutLists_storesNoListsKey(t *testing.T) {
	t.Parallel()
	value, err := SettingValue(validCloudflareInstance())
	if err != nil {
		t.Fatalf("SettingValue: %v", err)
	}
	if strings.Contains(string(value), "Lists") {
		t.Fatalf("value = %s, want no lists key on an instance that names none", value)
	}
}

func TestSettingValue_cloudflareLists_roundTrip(t *testing.T) {
	t.Parallel()
	want := cloudflareWithLists(
		CloudflareList{Name: "partners", ListID: "aaaa1111", Role: CloudflareRoleAllow, MinPrefixV4: 22, MinPrefixV6: 48},
		exceptionsList,
	)
	value, err := SettingValue(want)
	if err != nil {
		t.Fatalf("SettingValue: %v", err)
	}
	got, err := SettingInstance(settings.Setting{Name: want.Name, Value: value, Enabled: true})
	if err != nil {
		t.Fatalf("SettingInstance: %v", err)
	}
	if !slices.Equal(got.Cloudflare.Lists, want.Cloudflare.Lists) {
		t.Fatalf("lists = %+v, want %+v", got.Cloudflare.Lists, want.Cloudflare.Lists)
	}
}

// An earlier binary decodes the stored value into a config without the
// field. It must still read the block list it knows.
func TestSettingValue_cloudflareLists_readableWithoutTheField(t *testing.T) {
	t.Parallel()
	value, err := SettingValue(cloudflareWithLists(partnersList))
	if err != nil {
		t.Fatalf("SettingValue: %v", err)
	}
	var earlier struct {
		Cloudflare struct{ AccountID, ListID string } `json:"cloudflare"`
	}
	if err := json.Unmarshal(value, &earlier); err != nil {
		t.Fatalf("decode as an earlier binary: %v", err)
	}
	if earlier.Cloudflare.ListID != validCloudflareInstance().Cloudflare.ListID {
		t.Fatalf("block list = %q, want the configured one", earlier.Cloudflare.ListID)
	}
}

func toolNames(instance Instance) []string {
	instance.HasToken = true
	var out []string
	for _, entry := range toolEntriesFor([]Instance{instance}) {
		out = append(out, string(entry.ID))
	}
	return out
}

// An instance without lists is offered exactly today's three tools.
func TestToolEntries_cloudflareWithoutLists_offersOnlyTheBlockTools(t *testing.T) {
	t.Parallel()
	want := []string{"cloudflare.edge.block_ip", "cloudflare.edge.list_blocks", "cloudflare.edge.unblock_ip"}
	if got := toolNames(validCloudflareInstance()); !slices.Equal(got, want) {
		t.Fatalf("tools = %v, want %v", got, want)
	}
}

// Reading tools come with any extra list; writing tools only with an allow
// list, because there is nothing else they could write.
func TestToolEntries_cloudflareLists_offerToolsByRole(t *testing.T) {
	t.Parallel()
	reading := []string{
		"cloudflare.edge.block_ip", "cloudflare.edge.check_ip", "cloudflare.edge.list_blocks",
		"cloudflare.edge.list_entries", "cloudflare.edge.unblock_ip",
	}
	if got := toolNames(cloudflareWithLists(exceptionsList)); !slices.Equal(got, reading) {
		t.Errorf("reference only: tools = %v, want %v", got, reading)
	}
	writing := []string{
		"cloudflare.edge.allow_ips", "cloudflare.edge.block_ip", "cloudflare.edge.check_ip",
		"cloudflare.edge.list_blocks", "cloudflare.edge.list_entries",
		"cloudflare.edge.remove_allowed", "cloudflare.edge.unblock_ip",
	}
	if got := toolNames(cloudflareWithLists(partnersList, exceptionsList)); !slices.Equal(got, writing) {
		t.Errorf("with an allow list: tools = %v, want %v", got, writing)
	}
}

/*
A tool the instance does not offer is still the instance's.

The adversary is an MCP server that publishes the very id an instance withholds
— cloudflare.edge.allow_ips on an instance with no allow list. Falling through
to it would run an allow with none of the connector's guards and no decision
behind it. The id stays claimed: unavailable here, never delegated, and its
MCP twin is kept off the catalogue.
*/
func TestCloudflareLayer_aWithheldTool_isNeverDelegated(t *testing.T) {
	t.Parallel()
	remote := &fakeCloudflareLists{}
	base := &cachingBase{}
	layer := listsLayer(t, remote, validCloudflareInstance())
	layer.base = base
	call := engine.Call{
		Tool: "cloudflare.edge.allow_ips", RunID: "run-1", Seq: 3, DecidedBy: "usr_ana",
		Args: []byte(`{"list":"partners","entries":["45.10.20.7"]}`),
	}

	if err := layer.Reserve(t.Context(), call); err == nil {
		t.Error("Reserve accepted a withheld tool")
	}
	result, err := layer.Invoke(t.Context(), call)
	if base.invoked != 0 || len(remote.writes) != 0 {
		t.Fatalf("delegated %d times, wrote %d; want neither", base.invoked, len(remote.writes))
	}
	if err != nil || result.ErrorCode != CodeConnectorUnavailable {
		t.Fatalf("Invoke = %+v, %v; want refused as unavailable before any guard runs", result, err)
	}
	if _, enabled := layer.Effect(call.Tool); enabled {
		t.Error("the layer reports a withheld tool as available")
	}
	if _, _, _, ok := layer.Schema(call.Tool); ok {
		t.Error("the layer still describes a tool it does not offer")
	}
}

// The listing drops the MCP twin of a withheld id, and keeps everything else
// the MCP side offers.
func TestMergeToolEntries_aWithheldID_isNotTakenByTheBase(t *testing.T) {
	t.Parallel()
	instance := validCloudflareInstance()
	instance.HasToken = true
	base := []domain.ToolEntry{{ID: "cloudflare.edge.allow_ips"}, {ID: "github.create_issue"}}

	merged := mergeToolEntries(base, toolEntriesFor([]Instance{instance}), withheldToolIDs([]Instance{instance}))

	var ids []string
	for _, entry := range merged {
		ids = append(ids, string(entry.ID))
	}
	if slices.Contains(ids, "cloudflare.edge.allow_ips") || !slices.Contains(ids, "github.create_issue") {
		t.Fatalf("merged = %v, want the withheld id gone and the rest kept", ids)
	}
}
