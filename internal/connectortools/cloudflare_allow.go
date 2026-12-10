package connectortools

import (
	"context"
	"net/netip"
	"strings"

	"github.com/fuseone/agents/internal/connectors"
	"github.com/fuseone/agents/internal/domain"
	"github.com/fuseone/agents/internal/engine"
)

// cloudflareAllowPrefix marks an entry the connector added to an allow list.
// It is not the expiring prefix on purpose: the expiry job prunes by that one,
// and an allowed partner stays until somebody decides otherwise.
const cloudflareAllowPrefix = "fuseone:allow:"

// cloudflareNeverAllowed is refuseAlways as ranges, so a CIDR that merely
// overlaps private, loopback, link-local, multicast or unspecified space is
// refused as an address inside it would be.
var cloudflareNeverAllowed = []netip.Prefix{
	netip.MustParsePrefix("10.0.0.0/8"), netip.MustParsePrefix("172.16.0.0/12"),
	netip.MustParsePrefix("192.168.0.0/16"), netip.MustParsePrefix("127.0.0.0/8"),
	netip.MustParsePrefix("169.254.0.0/16"), netip.MustParsePrefix("224.0.0.0/4"),
	netip.MustParsePrefix("0.0.0.0/32"),
	netip.MustParsePrefix("fc00::/7"), netip.MustParsePrefix("::1/128"),
	netip.MustParsePrefix("fe80::/10"), netip.MustParsePrefix("ff00::/8"),
	netip.MustParsePrefix("::/128"),
}

func (l *Layer) invokeCloudflareLists(
	ctx context.Context, instance Instance, op connectors.Operation, call engine.Call,
) (engine.ToolResult, error) {
	credential := SecretValue{value: instance.Token}
	switch op.ID {
	case "cloudflare.list_entries":
		return l.cloudflareListEntries(ctx, instance, credential, call)
	case "cloudflare.check_ip":
		return l.cloudflareCheck(ctx, instance, credential, call)
	case "cloudflare.allow_ips":
		return l.cloudflareAllow(ctx, instance, credential, call)
	default:
		return l.cloudflareRemoveAllowed(ctx, instance, credential, call)
	}
}

/*
cloudflareAllow adds a batch to an allow list.

Opening access carries a decision's identity, as removing a block does: a
click or a standing approval, never a policy allow on its own. Every entry is
judged before anything is written, and one refusal refuses the batch — what a
person approved is exactly what goes in, or nothing does. The count is never
bounded; the width of each range is, by the list's minimum.
*/
func (l *Layer) cloudflareAllow(
	ctx context.Context, instance Instance, credential SecretValue, call engine.Call,
) (engine.ToolResult, error) {
	if call.DecidedBy == "" {
		return failed(CodeConnectorNeedsDecision), nil
	}
	var args struct {
		List    string   `json:"list"`
		Entries []string `json:"entries"`
		Reason  string   `json:"reason,omitempty"`
	}
	if !decodeStrict(call.Args, &args) || len(args.Entries) == 0 {
		return failed(CodeConnectorBadArguments), nil
	}
	list, ok := instance.Cloudflare.list(args.List)
	if !ok || list.Role != CloudflareRoleAllow {
		return failed(CodeConnectorBadArguments), nil
	}
	wanted, code := judgeAllowEntries(args.Entries, list)
	if code != "" {
		return failed(code), nil
	}
	cfg := instance.Cloudflare.forList(list.ListID)
	items, err := l.cloudflare.remote.Items(ctx, cfg, credential)
	if err != nil {
		return cloudflareFailure(err)
	}
	add, present := splitCovered(wanted, items)
	result := map[string]any{
		"operation": "cloudflare.allow_ips", "list": list.Name,
		"added": prefixStrings(add), "alreadyPresent": prefixStrings(present),
	}
	if len(add) > 0 {
		comment := commentWith(cloudflareAllowPrefix, l.cloudflare.now().UTC(), args.Reason)
		batch := make([]CloudflareListItem, 0, len(add))
		for _, entry := range add {
			batch = append(batch, CloudflareListItem{IP: cloudflareEntryText(entry), Comment: comment})
		}
		operationID, err := l.cloudflare.remote.AddItems(ctx, cfg, credential, batch)
		if err != nil {
			return cloudflareFailure(err)
		}
		result["operationId"], result["comment"] = operationID, comment
	}
	return l.storeJSON(ctx, call, domain.Labels{}, result)
}

// judgeAllowEntries parses every entry and refuses the batch on the first one
// that is not an address or range, or that the guards refuse. Duplicates
// collapse to one.
func judgeAllowEntries(raw []string, list CloudflareList) ([]netip.Prefix, string) {
	seen := make(map[netip.Prefix]bool, len(raw))
	out := make([]netip.Prefix, 0, len(raw))
	for _, entry := range raw {
		prefix, ok := parseAllowEntry(entry)
		if !ok {
			return nil, CodeConnectorBadArguments
		}
		if prefix.Bits() < list.minPrefix(prefix.Addr().Is4()) || neverAllowed(prefix) {
			return nil, CodeConnectorGuardRefused
		}
		if !seen[prefix] {
			seen[prefix] = true
			out = append(out, prefix)
		}
	}
	return out, ""
}

// parseAllowEntry reads one address or CIDR into its masked prefix. The
// IPv4-mapped IPv6 spelling is refused: it names an IPv4 range under an IPv6
// width, and which minimum would apply is exactly what must not be ambiguous.
func parseAllowEntry(raw string) (netip.Prefix, bool) {
	raw = strings.TrimSpace(raw)
	var prefix netip.Prefix
	if strings.Contains(raw, "/") {
		parsed, err := netip.ParsePrefix(raw)
		if err != nil {
			return netip.Prefix{}, false
		}
		prefix = parsed
	} else {
		addr, err := netip.ParseAddr(raw)
		if err != nil {
			return netip.Prefix{}, false
		}
		prefix = netip.PrefixFrom(addr, addr.BitLen())
	}
	if prefix.Addr().Is4In6() || prefix.Addr().Zone() != "" {
		return netip.Prefix{}, false
	}
	return prefix.Masked(), true
}

func neverAllowed(prefix netip.Prefix) bool {
	for _, refused := range cloudflareNeverAllowed {
		if refused.Overlaps(prefix) {
			return true
		}
	}
	return false
}

// splitCovered separates what the list already covers — the same entry or a
// wider one containing it — from what must be added.
func splitCovered(wanted []netip.Prefix, items []CloudflareListItem) (add, present []netip.Prefix) {
	existing := make([]netip.Prefix, 0, len(items))
	for _, item := range items {
		if prefix, ok := parseAllowEntry(item.IP); ok {
			existing = append(existing, prefix)
		}
	}
	for _, entry := range wanted {
		if coveredBy(entry, existing) {
			present = append(present, entry)
		} else {
			add = append(add, entry)
		}
	}
	return add, present
}

func coveredBy(entry netip.Prefix, existing []netip.Prefix) bool {
	for _, have := range existing {
		if have.Bits() <= entry.Bits() && have.Contains(entry.Addr()) {
			return true
		}
	}
	return false
}

// cloudflareEntryText is what the list stores: a single address as itself,
// a range in CIDR form.
func cloudflareEntryText(prefix netip.Prefix) string {
	if prefix.IsSingleIP() {
		return prefix.Addr().String()
	}
	return prefix.String()
}

func prefixStrings(prefixes []netip.Prefix) []string {
	out := make([]string, 0, len(prefixes))
	for _, prefix := range prefixes {
		out = append(out, cloudflareEntryText(prefix))
	}
	return out
}

/*
cloudflareRemoveAllowed takes one entry the connector added out of an allow
list. A person's entry is a person's decision and stays. Removing narrows
access, so it needs no decision of its own beyond what policy asks.
*/
func (l *Layer) cloudflareRemoveAllowed(
	ctx context.Context, instance Instance, credential SecretValue, call engine.Call,
) (engine.ToolResult, error) {
	var args struct {
		List   string `json:"list"`
		Entry  string `json:"entry"`
		Reason string `json:"reason,omitempty"`
	}
	if !decodeStrict(call.Args, &args) {
		return failed(CodeConnectorBadArguments), nil
	}
	list, ok := instance.Cloudflare.list(args.List)
	entry, parsed := parseAllowEntry(args.Entry)
	if !ok || list.Role != CloudflareRoleAllow || !parsed {
		return failed(CodeConnectorBadArguments), nil
	}
	cfg := instance.Cloudflare.forList(list.ListID)
	items, err := l.cloudflare.remote.Items(ctx, cfg, credential)
	if err != nil {
		return cloudflareFailure(err)
	}
	result := map[string]any{
		"operation": "cloudflare.remove_allowed", "list": list.Name,
		"removed": cloudflareEntryText(entry), "alreadyAbsent": true,
	}
	for _, item := range items {
		if have, ok := parseAllowEntry(item.IP); !ok || have != entry {
			continue
		}
		if !strings.HasPrefix(item.Comment, cloudflareAllowPrefix) {
			return failed(CodeConnectorGuardRefused), nil
		}
		operationID, err := l.cloudflare.remote.DeleteItem(ctx, cfg, credential, item.ID)
		if err != nil {
			return cloudflareFailure(err)
		}
		result["alreadyAbsent"], result["operationId"] = false, operationID
		break
	}
	return l.storeJSON(ctx, call, domain.Labels{}, result)
}
