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
person approved is exactly what goes in, or nothing does. A call carries at
most maxAllowEntriesPerCall entries, under a click or a standing approval
alike; the width of each range is bounded by the list's minimum.
*/
func (l *Layer) cloudflareAllow(
	ctx context.Context, instance Instance, credential SecretValue, call engine.Call,
) (engine.ToolResult, error) {
	if call.DecidedBy == "" {
		return failed(CodeConnectorNeedsDecision), nil
	}
	list, wanted, reason, code := allowRequest(instance, call)
	if code != "" {
		return failed(code), nil
	}
	cfg := instance.Cloudflare.forList(list.ListID)
	items, err := l.cloudflare.remote.Items(ctx, cfg, credential)
	if err != nil {
		return cloudflareFailure(err)
	}
	add, present := splitCovered(wanted, items)
	if len(items)+len(add) > cloudflareMaxEntries(cfg) {
		return failed(CodeConnectorListTooLarge), nil
	}
	result := map[string]any{
		"operation": "cloudflare.allow_ips", "list": list.Name,
		"added": prefixStrings(add), "alreadyPresent": prefixStrings(present),
	}
	if len(add) > 0 {
		comment := commentWith(cloudflareAllowPrefix, l.cloudflare.now().UTC(), reason)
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

// allowRequest reads an allow_ips call: an allow list of the instance, at
// most maxAllowEntriesPerCall entries, every one judged.
func allowRequest(instance Instance, call engine.Call) (CloudflareList, []netip.Prefix, string, string) {
	var args struct {
		List    string   `json:"list"`
		Entries []string `json:"entries"`
		Reason  string   `json:"reason,omitempty"`
	}
	if !decodeStrict(call.Args, &args) || len(args.Entries) == 0 ||
		len(args.Entries) > maxAllowEntriesPerCall {
		return CloudflareList{}, nil, "", CodeConnectorBadArguments
	}
	list, ok := instance.Cloudflare.list(args.List)
	if !ok || list.Role != CloudflareRoleAllow {
		return CloudflareList{}, nil, "", CodeConnectorBadArguments
	}
	wanted, code := judgeAllowEntries(args.Entries, list)
	return list, wanted, args.Reason, code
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

// splitCovered separates what the list already covers — the same entry or a
// wider one containing it — from what must be added. The list is indexed by
// width, so each wanted entry costs one lookup per width, not one per item.
func splitCovered(wanted []netip.Prefix, items []CloudflareListItem) (add, present []netip.Prefix) {
	existing := map[netip.Prefix]bool{}
	widths := map[int]bool{}
	for _, item := range items {
		if prefix, ok := parseAllowEntry(item.IP); ok {
			existing[prefix], widths[prefix.Bits()] = true, true
		}
	}
	for _, entry := range wanted {
		if coveredBy(entry, existing, widths) {
			present = append(present, entry)
		} else {
			add = append(add, entry)
		}
	}
	return add, present
}

func coveredBy(entry netip.Prefix, existing map[netip.Prefix]bool, widths map[int]bool) bool {
	for bits := range widths {
		if bits > entry.Bits() {
			continue
		}
		if wider, err := entry.Addr().Prefix(bits); err == nil && existing[wider] {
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
