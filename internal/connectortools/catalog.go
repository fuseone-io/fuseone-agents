package connectortools

import (
	"errors"
	"fmt"
	"slices"

	"github.com/fuseone/agents/internal/connectors"
	"github.com/fuseone/agents/internal/domain"
)

var (
	ErrUnavailable = errors.New("connector unavailable")
	ErrOutOfScope  = errors.New("connector out of scope")
	// ErrDuplicateInstance is a set holding one connector and name twice. The
	// tool id has no scope to tell them apart (NT-019).
	ErrDuplicateInstance = errors.New("connector: one instance name configured twice")
)

func operationEffect(op connectors.Operation) domain.Effect {
	effect := domain.EffectUnknown
	for _, candidate := range op.Effects {
		parsed, err := domain.ParseEffect(string(candidate))
		if err != nil {
			return domain.EffectUnknown
		}
		effect = maxEffect(effect, parsed)
	}
	return effect
}

func maxEffect(a, b domain.Effect) domain.Effect {
	if riskRank(b) > riskRank(a) {
		return b
	}
	return a
}

func riskRank(effect domain.Effect) int {
	switch effect {
	case domain.EffectRead:
		return 1
	case domain.EffectWrite:
		return 2
	case domain.EffectDestructive:
		return 3
	case domain.EffectFinancial:
		return 4
	default:
		return 0
	}
}

func schemaFor(operationID string) (map[string]any, bool) {
	switch operationID {
	case "vault.write_secret":
		return vaultWriteSchema(), true
	case "vault.read_metadata":
		return vaultReadMetadataSchema(), true
	case "vault.revoke_lease":
		return vaultRevokeLeaseSchema(), true
	case "sql.run_query_template":
		return sqlRunSchema(), true
	case "gravitee.inspect_subscription", "gravitee.accept_subscription":
		return graviteeSubscriptionSchema(), true
	case "cloudflare.block_ip":
		return cloudflareBlockSchema(), true
	case "cloudflare.unblock_ip":
		return cloudflareUnblockSchema(), true
	case "cloudflare.list_blocks":
		return cloudflareListSchema(), true
	case "cloudflare.list_entries":
		return cloudflareListEntriesSchema(), true
	case "cloudflare.check_ip":
		return cloudflareCheckSchema(), true
	case "cloudflare.allow_ips":
		return cloudflareAllowSchema(), true
	case "cloudflare.remove_allowed":
		return cloudflareRemoveAllowedSchema(), true
	case "elasticsearch.top_ips":
		return elasticsearchTopIPsSchema(), true
	case "elasticsearch.resource_history":
		return elasticsearchHistorySchema(), true
	case "evidence.check":
		return evidenceCheckSchema(), true
	case "evidence.collect":
		return evidenceCollectSchema(), true
	case "evidence.analyze":
		return evidenceAnalyzeSchema(), true
	case "keycloak.list_clients":
		return keycloakListSchema(), true
	case "keycloak.get_client":
		return keycloakClientSchema(), true
	case "keycloak.disable_client", "keycloak.enable_client":
		return keycloakWriteSchema(), true
	default:
		return nil, false
	}
}

func toolEntriesFor(instances []Instance) []domain.ToolEntry {
	var out []domain.ToolEntry
	for _, instance := range instances {
		connector, ok := connectorByID(instance.Connector)
		// A planned shape has a catalogue entry and no runtime. Offering its
		// operations would put tools on an agent's surface that no code can
		// answer, which reads to the model as a capability and to the operator
		// as a bug they caused by configuring an instance.
		if !ok || connector.Maturity != connectors.MaturityRuntime {
			continue
		}
		for _, op := range connector.Operations {
			if !instance.offers(op) {
				continue
			}
			id, err := instance.ToolID(op.ID)
			if err != nil {
				continue
			}
			out = append(out, domain.ToolEntry{
				ID: id, Server: fmt.Sprintf("connector:%s/%s", instance.Connector, instance.Name),
				Description: op.Summary, Effect: operationEffect(op),
				Untrusted: operationReads(op), OnSurface: true,
				Native: true, Scope: instance.Scope, Shared: instance.Reach().Shared,
			})
		}
	}
	slices.SortFunc(out, func(a, b domain.ToolEntry) int {
		if a.ID < b.ID {
			return -1
		}
		if a.ID > b.ID {
			return 1
		}
		return 0
	})
	return out
}

// withheldToolIDs are the ids configured instances own and do not offer. The
// listing keeps them off the catalogue whoever else publishes them.
func withheldToolIDs(instances []Instance) []domain.ToolID {
	var out []domain.ToolID
	for _, instance := range instances {
		connector, ok := connectorByID(instance.Connector)
		if !ok {
			continue
		}
		for _, op := range connector.Operations {
			if instance.offers(op) {
				continue
			}
			if id, err := instance.ToolID(op.ID); err == nil {
				out = append(out, id)
			}
		}
	}
	return out
}

func connectorByID(id string) (connectors.Connector, bool) {
	for _, connector := range connectors.Catalog() {
		if connector.ID == id {
			return connector, true
		}
	}
	return connectors.Connector{}, false
}

func operationReads(op connectors.Operation) bool {
	for _, effect := range op.Effects {
		if effect == connectors.EffectRead {
			return true
		}
	}
	return false
}
