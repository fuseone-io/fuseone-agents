package main

import "github.com/fuseone/agents/internal/connectortools"

// withNativeRuntimes adds the connectors that need nothing but an HTTP
// client. One function, so a test can build exactly what the worker builds.
func withNativeRuntimes(layer *connectortools.Layer) *connectortools.Layer {
	return layer.
		WithCloudflare(connectortools.NewCloudflareBlocker(connectortools.NewHTTPCloudflareClient(nil))).
		WithElasticsearch(connectortools.NewHTTPElasticsearchClient(nil)).
		WithEvidence(connectortools.NewHTTPEvidenceClient(nil)).
		WithKeycloak(connectortools.NewKeycloakClients(connectortools.NewHTTPKeycloakClient(nil)))
}
