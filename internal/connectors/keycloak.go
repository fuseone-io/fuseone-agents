package connectors

var keycloakConnector = Connector{
	ID:       "keycloak",
	Name:     "Keycloak clients",
	Category: CategorySecurity,
	Summary:  "Read the managed clients of one configured Keycloak realm (NT-021).",
	Maturity: MaturityRuntime,
	Guarantees: []string{
		"only the configured realm and the clients listed by internal id are ever read",
		"built-in clients, the master realm and the connector's own client are refused in code",
		"the connector logs in with its own client credentials and never as a user",
		"a stored secret never follows a changed address, realm or client",
	},
	Caveats: []string{
		"the service account's view-clients role reaches every client of the realm; only the connector's guards narrow it",
		"clients with Authorization Services or under secret rotation are reported as unsupported",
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
	},
}
