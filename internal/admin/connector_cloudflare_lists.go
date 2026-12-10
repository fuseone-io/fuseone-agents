package admin

import (
	"slices"

	"github.com/fuseone/agents/internal/connectortools"
	"github.com/fuseone/agents/internal/settings"
)

// cloudflareKeep names the Cloudflare fields a write left out, to be kept.
type cloudflareKeep struct{ lists, maxEntries bool }

/*
keptCloudflare carries a Cloudflare instance's stored extra lists and list
size into a write that did not name them, and judges the result as one
configuration.

A client that predates them sends the block list's fields alone; read as
"none", its save would drop an allow list somebody configured, or put a
raised size back to the default. The kept fields are validated again with the
new ones, because a block list moved onto an allow list's id is a conflict
neither write made on its own.
*/
func keptCloudflare(
	stored settings.Setting, instance connectortools.Instance, keep cloudflareKeep,
) (connectortools.Instance, error) {
	if !(keep.lists || keep.maxEntries) || instance.Connector != "cloudflare" || stored.Kind == "" {
		return instance, nil
	}
	was, err := connectortools.SettingInstance(stored)
	if err != nil {
		return instance, err
	}
	if was.Connector != "cloudflare" {
		return instance, nil
	}
	if keep.lists {
		instance.Cloudflare.Lists = slices.Clone(was.Cloudflare.Lists)
	}
	if keep.maxEntries {
		instance.Cloudflare.MaxEntries = was.Cloudflare.MaxEntries
	}
	return instance, connectortools.ValidateInstanceConfig(instance)
}
