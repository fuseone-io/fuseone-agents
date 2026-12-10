package admin

import (
	"slices"

	"github.com/fuseone/agents/internal/connectortools"
	"github.com/fuseone/agents/internal/settings"
)

/*
keptCloudflareLists carries a Cloudflare instance's stored extra lists into a
write that did not name them, and judges the result as one configuration.

A client that predates the lists sends the block list's fields alone; read as
"no lists", its save would drop an allow list somebody configured. The kept
lists are validated again with the new fields, because a block list moved onto
an allow list's id is a conflict neither write made on its own.
*/
func keptCloudflareLists(
	stored settings.Setting, instance connectortools.Instance, keep bool,
) (connectortools.Instance, error) {
	if !keep || instance.Connector != "cloudflare" || stored.Kind == "" {
		return instance, nil
	}
	was, err := connectortools.SettingInstance(stored)
	if err != nil {
		return instance, err
	}
	if was.Connector != "cloudflare" {
		return instance, nil
	}
	instance.Cloudflare.Lists = slices.Clone(was.Cloudflare.Lists)
	return instance, connectortools.ValidateInstanceConfig(instance)
}
