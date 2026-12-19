package connectors

var keycloakConnector = Connector{
	ID:       "keycloak",
	Name:     "Keycloak clients",
	Category: CategorySecurity,
	Summary:  "Read, disable and re-enable the managed clients of one configured Keycloak realm (NT-021).",
	Maturity: MaturityRuntime,
	Guarantees: []string{
		"only the configured realm and the clients listed by internal id are ever read or written",
		"every write carries a person's decision: a click on the card or a standing mandate",
		"a write sends only enabled and the service-account flag as read, and checks afterwards that nothing else moved",
		"built-in clients, the master realm and the connector's own client are refused in code",
		"the connector logs in with its own client credentials and never as a user",
		"a stored secret never follows a changed address, realm or client",
	},
	Caveats: []string{
		"the service account's view-clients and manage-clients roles reach every client of the realm; only the connector's guards narrow them",
		"disabling a client stops new tokens; access tokens already issued stay valid until they expire",
		"a change to Authorization Services, secret rotation or the service account made between the connector's read and its write is undone, undetected",
		"clients with Authorization Services or under secret rotation are reported as unsupported and never written",
	},
	Operations: []Operation{
		{
			ID:             "keycloak.list_clients",
			Name:           "List clients",
			Summary:        "Reads every managed client with its state: present, missing, renamed or unsupported.",
			Effects:        []Effect{EffectRead},
			Approval:       ApprovalNone,
			SecretHandling: SecretNone,
			CachePolicy:    CacheNever,
		},
		{
			ID:             "keycloak.get_client",
			Name:           "Get client",
			Summary:        "Reads one managed client by its clientId.",
			Effects:        []Effect{EffectRead},
			Approval:       ApprovalNone,
			SecretHandling: SecretNone,
			CachePolicy:    CacheNever,
		},
		{
			// Write, not destructive: every disable is undone by an enable,
			// for the clients the connector agrees to touch.
			ID:             "keycloak.disable_client",
			Name:           "Disable client",
			Summary:        "Disables one managed client so it gets no new tokens. Needs a person's decision.",
			Effects:        []Effect{EffectWrite},
			Approval:       ApprovalPolicy,
			SecretHandling: SecretNone,
			CachePolicy:    CacheNever,
		},
		{
			ID:             "keycloak.enable_client",
			Name:           "Enable client",
			Summary:        "Re-enables one managed client. Needs a person's decision.",
			Effects:        []Effect{EffectWrite},
			Approval:       ApprovalPolicy,
			SecretHandling: SecretNone,
			CachePolicy:    CacheNever,
		},
	},
}
