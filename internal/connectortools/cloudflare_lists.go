package connectortools

import (
	"fmt"
	"strings"

	"github.com/fuseone/agents/internal/connectors"
)

/*
Extra lists on a Cloudflare instance.

The block list is the instance's listId, and nothing here changes it. An
instance may also name further lists, each with a role: allow, which the
connector writes with entries a decision released, and reference, which it
only reads — an exception list, say. An instance that names none is offered
exactly the block tools it always was.
*/

const (
	CloudflareRoleAllow     = "allow"
	CloudflareRoleReference = "reference"

	// cloudflareBlockName is how check_ip names the block list. Reserved, so
	// no extra list can be mistaken for it.
	cloudflareBlockName = "block"

	defaultCloudflareMinPrefixV4 = 16
	defaultCloudflareMinPrefixV6 = 32

	maxCloudflareLists = 16
)

// CloudflareList is one extra list an instance reads, and writes when its
// role is allow.
type CloudflareList struct {
	Name   string
	ListID string
	Role   string
	// MinPrefixV4 and MinPrefixV6 bound how wide a range allow_ips may add.
	// Zero means the default; the count of entries is never bounded.
	MinPrefixV4 int `json:",omitempty"`
	MinPrefixV6 int `json:",omitempty"`
}

// cloudflareListOps are the operations an extra list brings. Every other
// cloudflare operation is the block list's and is always offered.
var cloudflareListOps = map[string]string{
	"cloudflare.list_entries":   "",
	"cloudflare.check_ip":       "",
	"cloudflare.allow_ips":      CloudflareRoleAllow,
	"cloudflare.remove_allowed": CloudflareRoleAllow,
}

// offers says whether this instance answers an operation. The catalogue and
// the layer ask the same question, so a tool not listed is not run either.
func (i Instance) offers(op connectors.Operation) bool {
	if i.Connector != "cloudflare" {
		return true
	}
	role, extra := cloudflareListOps[op.ID]
	if !extra {
		return true
	}
	for _, list := range i.Cloudflare.Lists {
		if role == "" || list.Role == role {
			return true
		}
	}
	return false
}

// forList is the same endpoint aimed at another list of the account.
func (c CloudflareConfig) forList(listID string) CloudflareConfig {
	c.ListID = listID
	return c
}

// list finds an extra list by name.
func (c CloudflareConfig) list(name string) (CloudflareList, bool) {
	for _, list := range c.Lists {
		if list.Name == name {
			return list, true
		}
	}
	return CloudflareList{}, false
}

func (l CloudflareList) minPrefix(is4 bool) int {
	switch {
	case is4 && l.MinPrefixV4 > 0:
		return l.MinPrefixV4
	case is4:
		return defaultCloudflareMinPrefixV4
	case l.MinPrefixV6 > 0:
		return l.MinPrefixV6
	default:
		return defaultCloudflareMinPrefixV6
	}
}

func validateCloudflareLists(name string, cfg CloudflareConfig) error {
	if len(cfg.Lists) > maxCloudflareLists {
		return fmt.Errorf("connector: cloudflare %s names more than %d lists", name, maxCloudflareLists)
	}
	names := map[string]bool{cloudflareBlockName: true}
	ids := map[string]bool{cfg.ListID: true}
	for _, list := range cfg.Lists {
		switch {
		case !ValidInstanceName(list.Name) || names[list.Name]:
			return fmt.Errorf("connector: cloudflare %s list name %q is invalid or taken", name, list.Name)
		case !cloudflareID.MatchString(list.ListID) || ids[list.ListID]:
			// The block list's own id among them: an allow list writing into
			// the list a firewall rule blocks with would block every partner.
			return fmt.Errorf("connector: cloudflare %s list %q needs its own valid list id", name, list.Name)
		case list.Role != CloudflareRoleAllow && list.Role != CloudflareRoleReference:
			return fmt.Errorf("connector: cloudflare %s list %q needs role allow or reference", name, list.Name)
		case list.MinPrefixV4 < 0 || list.MinPrefixV4 > 32 || list.MinPrefixV6 < 0 || list.MinPrefixV6 > 128:
			return fmt.Errorf("connector: cloudflare %s list %q has an impossible minimum prefix", name, list.Name)
		}
		names[list.Name], ids[list.ListID] = true, true
	}
	return nil
}

// cloudflareDescription names the configured lists in the tools that take a
// list, so the model knows what it may name.
func cloudflareDescription(instance Instance, op connectors.Operation) string {
	if _, extra := cloudflareListOps[op.ID]; !extra || len(instance.Cloudflare.Lists) == 0 {
		return op.Summary
	}
	parts := make([]string, 0, len(instance.Cloudflare.Lists))
	for _, list := range instance.Cloudflare.Lists {
		parts = append(parts, list.Name+" ("+list.Role+")")
	}
	return op.Summary + " Lists: " + strings.Join(parts, ", ") + "."
}
