package connectortools

import (
	"net/netip"
	"strings"
)

// maxAllowEntriesPerCall bounds one approval. A standing approval's daily
// ceiling counts calls, not entries, so without this one approval could open
// any number of ranges; ten thousand is a partner CSV, not a list dump.
const maxAllowEntriesPerCall = 10000

/*
cloudflareNeverAllowed is the IANA special-purpose address space, IPv4 and
IPv6, plus multicast and the deprecated site-local block. Allowing any of it
at the edge is never a partner's address: either a mistake, or a range that
reaches somewhere it should not. A CIDR that merely overlaps one is refused as
an address inside it would be.
*/
var cloudflareNeverAllowed = mustPrefixes(
	// IPv4: the special-purpose registry, RFC 6890 and its updates.
	"0.0.0.0/8", "10.0.0.0/8", "100.64.0.0/10", "127.0.0.0/8", "169.254.0.0/16",
	"172.16.0.0/12", "192.0.0.0/24", "192.0.2.0/24", "192.31.196.0/24",
	"192.52.193.0/24", "192.88.99.0/24", "192.168.0.0/16", "192.175.48.0/24",
	"198.18.0.0/15", "198.51.100.0/24", "203.0.113.0/24", "224.0.0.0/4",
	"240.0.0.0/4",
	// IPv6: the special-purpose registry, multicast and site-local. The
	// IPv4-mapped block is refused by the parser too; it is here so the set
	// is the registry, read whole.
	"::/128", "::1/128", "::ffff:0:0/96", "64:ff9b::/96", "64:ff9b:1::/48", "100::/64",
	"100:0:0:1::/64", "2001::/23", "2001:db8::/32", "2002::/16", "2620:4f:8000::/48", "3fff::/20",
	"5f00::/16", "fc00::/7", "fe80::/10", "fec0::/10", "ff00::/8",
)

func mustPrefixes(raw ...string) []netip.Prefix {
	out := make([]netip.Prefix, 0, len(raw))
	for _, prefix := range raw {
		out = append(out, netip.MustParsePrefix(prefix))
	}
	return out
}

func neverAllowed(prefix netip.Prefix) bool {
	for _, refused := range cloudflareNeverAllowed {
		if refused.Overlaps(prefix) {
			return true
		}
	}
	return false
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
