package connectors

var cloudflareConnector = Connector{
	ID:       "cloudflare",
	Name:     "Cloudflare block list",
	Category: CategorySecurity,
	Summary:  "Add attacker addresses to one configured Cloudflare IP list that a firewall rule blocks at the edge.",
	Maturity: MaturityRuntime,
	Guarantees: []string{
		"only the configured block list and the instance's allow lists are ever written, never a reference list, rules, zones or DNS",
		"allowing an address or range carries a human decision's identity, by click or by standing mandate, at most 10000 entries a call, and IANA special-purpose space is refused in code",
		"unblocking removes only entries the connector itself wrote; a person's entry or range is never undone",
		"blocking private, loopback, link-local, multicast, unspecified and instance-protected addresses is refused in code",
		"entries carry a machine-readable comment so an external job can expire them",
		"a daily ceiling bounds how many automatic entries the list holds at once",
		"removing an entry always carries a human decision's identity, by click or by standing mandate",
	},
	Caveats: []string{
		"expiry is an external job's duty; the connector only writes the timestamped comment it prunes by",
		"promoting a block to permanent lives in the operator's infrastructure repository, not here",
		"an allow list the connector writes is the connector's: an entry a person adds by hand while a write of the same entry applies may take the connector's comment, and with it become removable by the connector",
		"a list past the instance's size (maxEntries, 10000 by default) is refused by name rather than read in part by every tool that reads it whole; list_entries reads one page per call and pages a list of any size",
		"check_ip without a list reads every list of the instance whole, one after another; with large lists, name the list",
	},
	Operations: []Operation{
		{
			ID:             "cloudflare.list_blocks",
			Name:           "List blocks",
			Summary:        "Reads the configured block list's entries with their comments and ages.",
			Effects:        []Effect{EffectRead},
			Approval:       ApprovalNone,
			SecretHandling: SecretNone,
			CachePolicy:    CacheNever,
		},
		{
			ID:   "cloudflare.unblock_ip",
			Name: "Unblock IP",
			// Write like its sibling: removing an expiring, re-blockable
			// entry is reversible twice over. It may only remove what the
			// connector itself wrote — a person's entry is a person's
			// decision — so the worst a misled call restores is an address
			// the next sweep can block again.
			Summary:        "Removes one automatically blocked address from the configured list. Never touches a person's entry.",
			Effects:        []Effect{EffectWrite},
			Approval:       ApprovalPolicy,
			SecretHandling: SecretNone,
			CachePolicy:    CacheNever,
		},
		{
			ID:   "cloudflare.block_ip",
			Name: "Block IP",
			// Write, not destructive: the catalog reserves destructive for
			// what cannot be undone, and this block is reversible twice over
			// — an external job expires it and removing the entry restores
			// the address. Policy still decides whether a human approves it,
			// because the use case this exists for is the night shift no
			// human is awake for.
			Summary:        "Adds one literal IP address to the configured block list with an expiry comment.",
			Effects:        []Effect{EffectWrite},
			Approval:       ApprovalPolicy,
			SecretHandling: SecretNone,
			CachePolicy:    CacheNever,
		},
		// The four below are offered only by an instance that names extra
		// lists; an instance with the block list alone never shows them.
		{
			ID:             "cloudflare.list_entries",
			Name:           "List entries",
			Summary:        "Reads one page of one of the instance's extra lists — an allow list or a reference list — with its comments and the cursor to the next page.",
			Effects:        []Effect{EffectRead},
			Approval:       ApprovalNone,
			SecretHandling: SecretNone,
			CachePolicy:    CacheNever,
		},
		{
			ID:             "cloudflare.check_ip",
			Name:           "Check IP",
			Summary:        "Says which of the instance's lists, the block list included, hold one address or a range that covers it; or looks in one named list.",
			Effects:        []Effect{EffectRead},
			Approval:       ApprovalNone,
			SecretHandling: SecretNone,
			CachePolicy:    CacheNever,
		},
		{
			ID:   "cloudflare.allow_ips",
			Name: "Allow IPs",
			// Write, released by a decision: it opens access, so like removing
			// a block it runs only with a click or a standing approval behind
			// it. The entries never expire; the comment the expiry job prunes
			// by is not theirs.
			Summary:        "Adds up to 10000 addresses and CIDR ranges in one call to an allow list. Entries do not expire.",
			Effects:        []Effect{EffectWrite},
			Approval:       ApprovalPolicy,
			SecretHandling: SecretNone,
			CachePolicy:    CacheNever,
		},
		{
			ID:             "cloudflare.remove_allowed",
			Name:           "Remove allowed entry",
			Summary:        "Removes one entry carrying the connector's comment from an allow list. An entry without it is refused.",
			Effects:        []Effect{EffectWrite},
			Approval:       ApprovalPolicy,
			SecretHandling: SecretNone,
			CachePolicy:    CacheNever,
		},
	},
}
