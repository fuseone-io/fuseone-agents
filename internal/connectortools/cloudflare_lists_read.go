package connectortools

import (
	"context"
	"net/netip"
	"strings"

	"github.com/fuseone/agents/internal/domain"
	"github.com/fuseone/agents/internal/engine"
)

// maxCloudflareCursorBytes bounds the cursor a call hands back. Cloudflare's
// cursors are short; one past this did not come from it.
const maxCloudflareCursorBytes = 1024

/*
cloudflareListEntries reads one page of one extra list, and the cursor to the
next: a list of any size is read without one result holding all of it. It
is the one read maxEntries does not bound: a call holds one page, whatever the
list's size.
Comments are remote text that may have come through a model or a person:
labeled untrusted, so checkTaint sees any write they later steer.
*/
func (l *Layer) cloudflareListEntries(
	ctx context.Context, instance Instance, credential SecretValue, call engine.Call,
) (engine.ToolResult, error) {
	var args struct {
		List   string `json:"list"`
		Cursor string `json:"cursor,omitempty"`
	}
	if !decodeStrict(call.Args, &args) || len(args.Cursor) > maxCloudflareCursorBytes {
		return failed(CodeConnectorBadArguments), nil
	}
	list, ok := instance.Cloudflare.list(args.List)
	if !ok {
		return failed(CodeConnectorBadArguments), nil
	}
	items, next, err := l.cloudflare.remote.ItemsPage(ctx,
		instance.Cloudflare.forList(list.ListID), credential, args.Cursor)
	if err != nil {
		return cloudflareFailure(err)
	}
	entries := make([]map[string]any, 0, len(items))
	for _, item := range items {
		entries = append(entries, map[string]any{
			"entry": item.IP, "comment": item.Comment, "createdOn": item.CreatedOn,
		})
	}
	result := map[string]any{
		"operation": "cloudflare.list_entries", "list": list.Name, "role": list.Role,
		"entries": entries,
	}
	if next != "" {
		result["nextCursor"] = next
	}
	return l.storeJSON(ctx, call, domain.NewLabels(domain.LabelUntrusted), result)
}

// cloudflareCheck answers which of the instance's lists — the block list and
// every extra one, or the one named — hold an address or a range covering it.
func (l *Layer) cloudflareCheck(
	ctx context.Context, instance Instance, credential SecretValue, call engine.Call,
) (engine.ToolResult, error) {
	var args struct {
		IP   string `json:"ip"`
		List string `json:"list,omitempty"`
	}
	if !decodeStrict(call.Args, &args) {
		return failed(CodeConnectorBadArguments), nil
	}
	addr, err := netip.ParseAddr(strings.TrimSpace(args.IP))
	lists, known := checkedLists(instance.Cloudflare, args.List)
	if err != nil || !known {
		return failed(CodeConnectorBadArguments), nil
	}
	matches := []map[string]any{}
	for _, list := range lists {
		items, err := l.cloudflare.remote.Items(ctx, instance.Cloudflare.forList(list.ListID), credential)
		if err != nil {
			return cloudflareFailure(err)
		}
		for _, item := range items {
			if cloudflareEntryCovers(item.IP, addr) {
				matches = append(matches, map[string]any{
					"list": list.Name, "role": list.Role, "entry": item.IP, "comment": item.Comment,
				})
			}
		}
	}
	return l.storeJSON(ctx, call, domain.NewLabels(domain.LabelUntrusted), map[string]any{
		"operation": "cloudflare.check_ip", "ip": addr.Unmap().String(), "matches": matches,
	})
}

// checkedLists are the lists check_ip reads: every one, block list first, or
// the one named — "block" naming the block list.
func checkedLists(cfg CloudflareConfig, name string) ([]CloudflareList, bool) {
	block := CloudflareList{Name: cloudflareBlockName, ListID: cfg.ListID, Role: cloudflareBlockName}
	switch name {
	case "":
		return append([]CloudflareList{block}, cfg.Lists...), true
	case cloudflareBlockName:
		return []CloudflareList{block}, true
	}
	list, ok := cfg.list(name)
	return []CloudflareList{list}, ok
}

func cloudflareListEntriesSchema() map[string]any {
	return objectSchema(map[string]any{
		"list":   stringProp("Name of one of the instance's extra lists, as the tool description names them."),
		"cursor": stringProp("The nextCursor of the previous page, to read the next one. Omit for the first page."),
	}, "list")
}

func cloudflareCheckSchema() map[string]any {
	return objectSchema(map[string]any{
		"ip":   stringProp("One literal IPv4 or IPv6 address to look up."),
		"list": stringProp("Optional: one list to look in, \"block\" for the block list. Omit to look in every list of the instance."),
	}, "ip")
}

func cloudflareAllowSchema() map[string]any {
	return objectSchema(map[string]any{
		"list": stringProp("Name of an allow list of the instance."),
		"entries": map[string]any{
			"type":        "array",
			"minItems":    1,
			"maxItems":    maxAllowEntriesPerCall,
			"items":       map[string]any{"type": "string"},
			"description": "Addresses and CIDR ranges to allow, at most 10000 per call. One that is invalid, private, reserved or wider than the list allows refuses the whole call.",
		},
		"reason": stringProp("Short plain-text reason, kept in each entry's comment."),
	}, "list", "entries")
}

func cloudflareRemoveAllowedSchema() map[string]any {
	return objectSchema(map[string]any{
		"list":   stringProp("Name of an allow list of the instance."),
		"entry":  stringProp("The address or CIDR range to remove, as added. Only entries the connector added can be removed."),
		"reason": stringProp("Short plain-text reason for removing it."),
	}, "list", "entry")
}

func objectSchema(properties map[string]any, required ...string) map[string]any {
	return map[string]any{
		"type": "object", "properties": properties,
		"required": required, "additionalProperties": false,
	}
}

func stringProp(description string) map[string]any {
	return map[string]any{"type": "string", "description": description}
}
