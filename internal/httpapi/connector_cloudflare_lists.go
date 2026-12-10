package httpapi

import (
	"github.com/fuseone/agents/internal/connectortools"
	"github.com/fuseone/agents/internal/httpapi/openapi"
)

// cloudflareListsToAPI renders the extra lists, or nothing for an instance
// that names none, so its shape on the wire is the one it always had.
func cloudflareListsToAPI(lists []connectortools.CloudflareList) *[]openapi.ConnectorCloudflareList {
	if len(lists) == 0 {
		return nil
	}
	out := make([]openapi.ConnectorCloudflareList, 0, len(lists))
	for _, list := range lists {
		item := openapi.ConnectorCloudflareList{
			Name: list.Name, ListId: list.ListID, Role: openapi.ConnectorCloudflareListRole(list.Role),
		}
		if list.MinPrefixV4 != 0 {
			item.MinPrefixV4 = ptr(list.MinPrefixV4)
		}
		if list.MinPrefixV6 != 0 {
			item.MinPrefixV6 = ptr(list.MinPrefixV6)
		}
		out = append(out, item)
	}
	return &out
}

func cloudflareListsFromInput(in *[]openapi.ConnectorCloudflareList) []connectortools.CloudflareList {
	if in == nil {
		return nil
	}
	out := make([]connectortools.CloudflareList, 0, len(*in))
	for _, list := range *in {
		out = append(out, connectortools.CloudflareList{
			Name: list.Name, ListID: list.ListId, Role: string(list.Role),
			MinPrefixV4: deref(list.MinPrefixV4), MinPrefixV6: deref(list.MinPrefixV6),
		})
	}
	return out
}

// keepsCloudflareLists is a write that sent a Cloudflare configuration
// without naming lists: the stored ones stay. An empty array removes them.
func keepsCloudflareLists(body openapi.ConnectorInstanceInput) bool {
	return body.Cloudflare != nil && body.Cloudflare.Lists == nil
}

// keepsCloudflareMaxEntries is the same for the list size.
func keepsCloudflareMaxEntries(body openapi.ConnectorInstanceInput) bool {
	return body.Cloudflare != nil && body.Cloudflare.MaxEntries == nil
}
