package admin_test

import (
	"context"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/fuseone/agents/internal/admin"
	"github.com/fuseone/agents/internal/domain"
	"github.com/fuseone/agents/internal/settings"
	"github.com/fuseone/agents/internal/vault"
)

/*
Moving a connector instance (NT-020, part 2). The platform moves an instance
in any direction: same name, configuration, token and areas with access, at
another scope, with the token sealed again there. Every refusal is answered
before anything is written.
*/

var (
	atAcme = domain.Scope{Company: "acme"}
	atFin  = domain.Scope{Company: "acme", Area: "fin"}
)

// expecting is the If-Match a client sends back with the revision it read.
func expecting(revision domain.Revision) domain.IfMatch {
	header := string(revision)
	parsed, err := domain.ParseIfMatch(&header)
	if err != nil {
		panic(err) // a revision this server minted always parses
	}
	return parsed
}

func move(instances *admin.ConnectorInstances, m admin.ConnectorMove) (domain.Revision, error) {
	m.By, m.Audit = "usr_root", platform
	return instances.MoveConnectorInstance(context.Background(), m)
}

// edgeAtCX stores the Cloudflare instance "edge" at acme/cx with a token, and
// answers its revision.
func edgeAtCX(t *testing.T, instances *admin.ConnectorInstances, shared *[]domain.AreaID) domain.Revision {
	t.Helper()
	token := "cf-token"
	revision, err := instances.WriteConnectorInstance(context.Background(), admin.ConnectorWrite{
		By: "usr_ana", ScopeKind: settings.ScopeArea, Scope: sharedOrigin,
		Instance: cloudflareInstance(), Token: &token, SharedWith: shared,
	})
	if err != nil {
		t.Fatalf("store edge: %v", err)
	}
	return revision
}

func TestMoveConnectorInstance_storesItAtTheTargetWithItsTokenSealedThere(t *testing.T) {
	instances, pool := sharedFixture(t)
	revision := edgeAtCX(t, instances, nil)

	moved, err := move(instances, admin.ConnectorMove{
		Name: "edge", ToKind: settings.ScopeArea, To: atFin, Expect: expecting(revision),
	})
	if err != nil {
		t.Fatalf("MoveConnectorInstance: %v", err)
	}
	read, at, err := instances.ConnectorInstanceNamed(context.Background(), settings.ScopeArea, atFin, "edge")
	if err != nil || at != moved {
		t.Fatalf("read at the target = (%s, %v), want revision %s", at, err, moved)
	}
	if !read.HasToken || read.Cloudflare.AccountID != cloudflareInstance().Cloudflare.AccountID {
		t.Errorf("moved = %+v, want the same configuration, with its token", read)
	}
	// The sealed data names its scope: the token opens at the target's key.
	opened, err := settingsOn(t, pool).Reveal(context.Background(), settings.ScopeArea, atFin, settings.KindConnectorInstance, "edge")
	if err != nil || opened.Secret != "cf-token" {
		t.Errorf("token at the target = (%q, %v), want it sealed again there", opened.Secret, err)
	}
	if _, _, err := instances.ConnectorInstanceNamed(context.Background(), settings.ScopeArea, sharedOrigin, "edge"); !errors.Is(err, admin.ErrConnectorInstanceUnknown) {
		t.Errorf("origin still holds it: %v", err)
	}
	var recorded int
	if err := pool.QueryRow(context.Background(), `select count(*) from admin_events
		where action = 'connector_instance.moved' and target = 'edge'`).Scan(&recorded); err != nil || recorded != 2 {
		t.Errorf("trail = %d, %v; want the move recorded at both scopes", recorded, err)
	}
}

func TestMoveConnectorInstance_refusals_writeNothing(t *testing.T) {
	for name, one := range map[string]struct {
		shared *[]domain.AreaID
		move   func(admin.ConnectorMove) admin.ConnectorMove
		is     func(error) bool
	}{
		"no If-Match": {nil, func(m admin.ConnectorMove) admin.ConnectorMove { m.Expect = domain.IfMatch{}; return m },
			func(err error) bool { return errors.Is(err, admin.ErrConnectorMoveNeedsIfMatch) }},
		"a stale revision": {nil, func(m admin.ConnectorMove) admin.ConnectorMove {
			m.Expect = expecting(`"v1-stale"`)
			return m
		}, func(err error) bool { var s *domain.StaleError; return errors.As(err, &s) }},
		"an unknown instance": {nil, func(m admin.ConnectorMove) admin.ConnectorMove { m.Name = "nobody"; return m },
			func(err error) bool { return errors.Is(err, admin.ErrConnectorInstanceUnknown) }},
		"the scope it is at": {nil, func(m admin.ConnectorMove) admin.ConnectorMove { m.To = sharedOrigin; return m },
			func(err error) bool { return errors.Is(err, admin.ErrMoveTargetInvalid) }},
		"an unregistered area": {nil, func(m admin.ConnectorMove) admin.ConnectorMove {
			m.To = domain.Scope{Company: "acme", Area: "legal"}
			return m
		}, func(err error) bool { return errors.Is(err, admin.ErrMoveTargetInvalid) }},
		"areas with access, to the company": {areas("fin"), func(m admin.ConnectorMove) admin.ConnectorMove {
			m.ToKind, m.To = settings.ScopeCompany, atAcme
			return m
		}, func(err error) bool { return errors.Is(err, admin.ErrMoveSharedAreas) }},
		"areas with access, to another company": {areas("fin"), func(m admin.ConnectorMove) admin.ConnectorMove {
			m.To = domain.Scope{Company: "globex", Area: "lab"}
			return m
		}, func(err error) bool { return errors.Is(err, admin.ErrMoveSharedAreas) }},
		"areas with access, to one of them": {areas("fin"), func(m admin.ConnectorMove) admin.ConnectorMove { return m },
			func(err error) bool { return errors.Is(err, admin.ErrMoveSharedAreas) }},
	} {
		t.Run(name, func(t *testing.T) {
			instances, _ := sharedFixture(t)
			revision := edgeAtCX(t, instances, one.shared)
			m := one.move(admin.ConnectorMove{
				Name: "edge", ToKind: settings.ScopeArea, To: atFin, Expect: expecting(revision),
			})
			if _, err := move(instances, m); !one.is(err) {
				t.Fatalf("err = %v", err)
			}
			if _, at, err := instances.ConnectorInstanceNamed(context.Background(), settings.ScopeArea, sharedOrigin, "edge"); err != nil || at != revision {
				t.Fatalf("origin = (%s, %v), want it untouched at %s", at, err, revision)
			}
		})
	}
}

// Moving a Vault can break every instance bound to it; the set is judged as
// it would be after the move.
func TestMoveConnectorInstance_aVaultItsBindingsNeed_isRefused(t *testing.T) {
	instances, _ := sharedGravitee(t)
	_, revision, err := instances.ConnectorInstanceNamed(context.Background(), settings.ScopeArea, sharedOrigin, "secrets")
	if err != nil {
		t.Fatalf("read the Vault: %v", err)
	}
	_, err = move(instances, admin.ConnectorMove{
		Name: "secrets", ToKind: settings.ScopeArea, To: atFin, Expect: expecting(revision),
	})
	if !errors.Is(err, admin.ErrMoveBreaksBinding) {
		t.Fatalf("err = %v, want the broken binding", err)
	}
}

// Unsettled attempts the instance would no longer reach refuse the move, strand
// or not: they settle by resolving it from their own scope.
func TestMoveConnectorInstance_unsettledAttemptsOutOfTheNewReach_areRefused(t *testing.T) {
	instances, pool := sharedFixture(t)
	revision := edgeAtCX(t, instances, nil)
	plantUnsettledAttempt(t, pool, "edge", "acme", "cx")

	_, err := move(instances, admin.ConnectorMove{
		Name: "edge", ToKind: settings.ScopeArea, To: atFin, Expect: expecting(revision), Strand: true,
	})
	var unsettled *admin.UnsettledAttempts
	if !errors.As(err, &unsettled) || unsettled.Count != 1 {
		t.Fatalf("err = %v, want one unsettled attempt", err)
	}
	// To the company the attempt is still reached: the move goes ahead.
	if _, err := move(instances, admin.ConnectorMove{
		Name: "edge", ToKind: settings.ScopeCompany, To: atAcme, Expect: expecting(revision),
	}); err != nil {
		t.Fatalf("a move that still reaches the attempt: %v", err)
	}
}

func TestMoveConnectorInstance_agentsItWouldStrand_refusedUnlessStranded(t *testing.T) {
	instances, pool := sharedFixture(t)
	revision := edgeAtCX(t, instances, nil)
	inCX := plantAgent(t, pool, "acme", "cx", "cloudflare.edge.block_ip")
	plantAgent(t, pool, "acme", "ops", "cloudflare.edge.block_ip") // already out of reach

	_, err := move(instances, admin.ConnectorMove{
		Name: "edge", ToKind: settings.ScopeArea, To: atFin, Expect: expecting(revision),
	})
	var stranded *admin.MoveStrandsAgents
	if !errors.As(err, &stranded) || len(stranded.Agents) != 1 || stranded.Agents[0].Agent != inCX {
		t.Fatalf("err = %v, want %s alone", err, inCX)
	}
	if _, err := move(instances, admin.ConnectorMove{
		Name: "edge", ToKind: settings.ScopeArea, To: atFin, Expect: expecting(revision), Strand: true,
	}); err != nil {
		t.Fatalf("move with strand: %v", err)
	}
}

// The areas with access travel with the instance.
func TestMoveConnectorInstance_carriesTheAreasWithAccess(t *testing.T) {
	instances, _ := sharedFixture(t)
	revision := edgeAtCX(t, instances, areas("ops"))
	if _, err := move(instances, admin.ConnectorMove{
		Name: "edge", ToKind: settings.ScopeArea, To: atFin, Expect: expecting(revision),
	}); err != nil {
		t.Fatalf("move: %v", err)
	}
	read, _, err := instances.ConnectorInstanceNamed(context.Background(), settings.ScopeArea, atFin, "edge")
	if err != nil || len(read.SharedWith) != 1 || read.SharedWith[0] != "ops" {
		t.Fatalf("moved = %+v, %v; want ops kept", read.Instance, err)
	}
}

func settingsOn(t *testing.T, pool *pgxpool.Pool) *settings.Store {
	t.Helper()
	v, err := vault.New(make([]byte, 32), "test")
	if err != nil {
		t.Fatalf("vault: %v", err)
	}
	return settings.NewStore(pool, v)
}
