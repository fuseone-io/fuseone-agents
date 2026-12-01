package admin_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/fuseone/agents/internal/admin"
	"github.com/fuseone/agents/internal/connectortools"
	"github.com/fuseone/agents/internal/domain"
	"github.com/fuseone/agents/internal/settings"
	"github.com/fuseone/agents/internal/testdb"
	"github.com/fuseone/agents/internal/ticket"
	"github.com/fuseone/agents/internal/vault"
)

/*
The attempt fence (NT-020): creating a Gravitee attempt and removing the area it
was made from meet on the instance's row. Whichever locks it first, the other
sees what it did. Each test holds one side and makes the other wait on it.
*/

// An attempt being created holds the row: the removal waits for it to commit,
// then counts it, and is refused.
func TestRemovingAnArea_waitsForAnAttemptBeingCreated_andCountsIt(t *testing.T) {
	_, pool := sharedGravitee(t)
	key, revision := awaitingRevision(t, pool)
	c := testdb.NewContention(t, 1)
	writer := connectorInstancesOn(t, c.Pool)

	results := c.OverlapCommitting(t, `
		with locked as (
			select 1 from settings where kind = 'connector_instance' and name = 'apim' for share
		)
		insert into governed_external_attempts (
			idem_key, attempt_kind, ticket_key, revision, run_id, approval_at_seq, call_seq,
			instance_name, company_id, area_id, contract_digest, snapshot_ref, snapshot_digest,
			target_id, decided_by, next_check_at, deadline_at, created_at, updated_at
		)
		select $1, 'gravitee.accept_subscription', $1, $2, 'run-fence', 5, 1,
			'apim', 'acme', 'fin', 'c', 's', 'd', 'sub-42', 'usr_approver',
			now(), now() + interval '1 day', now(), now()
		from locked`, []any{key, revision},
		[]func() error{func() error { return removeFin(writer) }})

	var unsettled *admin.UnsettledAttempts
	if !errors.As(results[0], &unsettled) || unsettled.Count != 1 {
		t.Fatalf("removal = %v, want it to count the attempt it waited for", results[0])
	}
}

// A removal holds the row: the attempt waits for it to commit, reads the row as
// written, and is refused.
func TestCreatingAnAttempt_waitsForARemoval_andReadsWhatItWrote(t *testing.T) {
	sharedGravitee(t)
	c := testdb.NewContention(t, 1)

	results := c.OverlapCommitting(t, `
		update settings set value = value - 'sharedWith'
		where kind = 'connector_instance' and name = 'apim'`, nil,
		[]func() error{func() error {
			tx, err := c.Pool.Begin(context.Background())
			if err != nil {
				return err
			}
			defer func() { _ = tx.Rollback(context.Background()) }()
			return connectortools.GraviteeAttemptFence{}.Admit(context.Background(), tx,
				ticket.ExternalAttemptInput{Instance: "apim", Scope: domain.Scope{Company: "acme", Area: "fin"}})
		}})

	if !errors.Is(results[0], connectortools.ErrAttemptOutOfReach) {
		t.Fatalf("attempt = %v, want it refused by the row as the removal wrote it", results[0])
	}
}

// sharedGravitee stores a Gravitee instance at acme/cx, bound to a Vault there
// and shared with fin.
func sharedGravitee(t *testing.T) (*admin.ConnectorInstances, *pgxpool.Pool) {
	t.Helper()
	instances, pool := sharedFixture(t)
	ctx := context.Background()
	token := "vault-token"
	secrets := vaultInstance("secrets", true)
	secrets.Vault.AllowedPathPrefixes = []string{"integrations/gravitee"}
	if _, err := instances.WriteConnectorInstance(ctx, admin.ConnectorWrite{
		By: "usr_ana", ScopeKind: settings.ScopeArea, Scope: sharedOrigin, Instance: secrets, Token: &token,
	}); err != nil {
		t.Fatalf("store the Vault: %v", err)
	}
	if _, err := instances.WriteConnectorInstance(ctx, admin.ConnectorWrite{
		By: "usr_ana", ScopeKind: settings.ScopeArea, Scope: sharedOrigin,
		Instance: graviteeAdminInstance(), SharedWith: areas("fin"),
	}); err != nil {
		t.Fatalf("store the Gravitee instance: %v", err)
	}
	if _, err := pool.Exec(ctx, `delete from governed_external_attempts where instance_name = 'apim'`); err != nil {
		t.Fatalf("clean attempts: %v", err)
	}
	return instances, pool
}

func connectorInstancesOn(t *testing.T, pool *pgxpool.Pool) *admin.ConnectorInstances {
	t.Helper()
	v, err := vault.New(make([]byte, 32), "test")
	if err != nil {
		t.Fatalf("vault: %v", err)
	}
	return admin.NewConnectorInstances(pool, settings.NewStore(pool, v))
}

func removeFin(instances *admin.ConnectorInstances) error {
	_, err := instances.WriteConnectorInstance(context.Background(), admin.ConnectorWrite{
		By: "usr_ana", ScopeKind: settings.ScopeArea, Scope: sharedOrigin,
		Instance: graviteeAdminInstance(), SharedWith: areas(), Strand: true,
	})
	return err
}

// awaitingRevision opens a ticket and brings it to awaiting approval, so an
// attempt can name a revision that exists.
func awaitingRevision(t *testing.T, pool *pgxpool.Pool) (string, int64) {
	t.Helper()
	ctx := context.Background()
	now := time.Now().UTC()
	origin := ticket.Origin{Connection: "fence-test", Conversation: "C-fence", Root: fmt.Sprint(now.UnixNano())}
	key, err := ticket.Key(origin.Connection, origin.Conversation, origin.Root)
	if err != nil {
		t.Fatalf("ticket key: %v", err)
	}
	store := ticket.NewPostgres(pool)
	opened, _, err := store.Open(ctx, ticket.OpenInput{
		Key: key, Origin: origin, Scope: domain.Scope{Company: "acme", Area: "fin"},
		Agent: "gateway-support", RunAs: "usr_gateway", RequestedBy: "usr_requester",
		AddressedBy: "app:support", EventID: "event-fence-" + origin.Root,
		Draft: ticket.ContentRef{Ref: "ticket://draft", Digest: "sha256:draft"}, At: now,
	})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	snapshot := ticket.ContentRef{Ref: "run://snapshot", Digest: "sha256:snapshot"}
	if _, _, err := store.RecordInspection(ctx, ticket.InspectionInput{Ref: opened.Current.Ref, Snapshot: snapshot, At: now}); err != nil {
		t.Fatalf("RecordInspection: %v", err)
	}
	if _, _, err := store.AwaitApproval(ctx, ticket.ApprovalInput{
		Ref: opened.Current.Ref, RunID: "run-fence", AtSeq: 5, Snapshot: snapshot, At: now,
	}); err != nil {
		t.Fatalf("AwaitApproval: %v", err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `delete from governed_external_attempts where ticket_key = $1`, string(key))
	})
	return string(key), opened.Current.Ref.Revision
}

// The count runs while the write holds the connector's row, so it must not
// read every attempt: settled and manual ones accumulate.
func TestUnsettledAttemptsSQL_isServedByAnIndex(t *testing.T) {
	pool := testdb.Pool(t)
	ctx := t.Context()
	// Seeded and planned in one transaction that is rolled back, without the
	// foreign key: the ticket revisions are beside the point.
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	if _, err := tx.Exec(ctx, `
		set local session_replication_role = replica;
		insert into governed_external_attempts (
			idem_key, attempt_kind, ticket_key, revision, run_id, approval_at_seq, call_seq,
			instance_name, company_id, area_id, contract_digest, snapshot_ref, snapshot_digest,
			target_id, decided_by, status, result_ref, result_digest, outcome_code, settled,
			deadline_at, created_at, updated_at
		)
		select 'plan-' || g, 'gravitee.accept_subscription', 'plan-' || g, 1, 'run', 1, 1,
			'apim-' || (g % 50), 'acme', 'fin', 'c', 's', 'd', 't', 'usr', 'confirmed', 'r', 'd', 'ok', true,
			now(), now(), now()
		from generate_series(1, 5000) g;
		analyze governed_external_attempts;`); err != nil {
		t.Fatalf("seed: %v", err)
	}
	rows, err := tx.Query(ctx, "explain "+admin.UnsettledAttemptsSQL, "apim", "acme", []string{"fin"})
	if err != nil {
		t.Fatalf("explain: %v", err)
	}
	plan := ""
	for rows.Next() {
		var line string
		if err := rows.Scan(&line); err != nil {
			t.Fatalf("scan: %v", err)
		}
		plan += line + "\n"
	}
	rows.Close()
	if strings.Contains(plan, "Seq Scan on governed_external_attempts") {
		t.Errorf("the count reads every attempt:\n%s", plan)
	}
}

// An attempt being created holds the row: the move waits for it to commit,
// then counts it out of the new reach, and is refused.
func TestMovingAnInstance_waitsForAnAttemptBeingCreated_andCountsIt(t *testing.T) {
	instances, pool := sharedFixture(t)
	token := "cf-token"
	revision, err := instances.WriteConnectorInstance(context.Background(), admin.ConnectorWrite{
		By: "usr_ana", ScopeKind: settings.ScopeArea, Scope: sharedOrigin, Instance: cloudflareInstance(), Token: &token,
	})
	if err != nil {
		t.Fatalf("store edge: %v", err)
	}
	key, ticketRevision := awaitingRevision(t, pool)
	c := testdb.NewContention(t, 1)
	mover := connectorInstancesOn(t, c.Pool)

	results := c.OverlapCommitting(t, `
		with locked as (
			select 1 from settings where kind = 'connector_instance' and name = 'edge' for share
		)
		insert into governed_external_attempts (
			idem_key, attempt_kind, ticket_key, revision, run_id, approval_at_seq, call_seq,
			instance_name, company_id, area_id, contract_digest, snapshot_ref, snapshot_digest,
			target_id, decided_by, next_check_at, deadline_at, created_at, updated_at
		)
		select $1, 'gravitee.accept_subscription', $1, $2, 'run-fence', 5, 1,
			'edge', 'acme', 'cx', 'c', 's', 'd', 'sub-42', 'usr_approver',
			now(), now() + interval '1 day', now(), now()
		from locked`, []any{key, ticketRevision},
		[]func() error{func() error {
			_, err := mover.MoveConnectorInstance(context.Background(), admin.ConnectorMove{
				By: "usr_root", Audit: platform, Name: "edge", ToKind: settings.ScopeArea,
				To: domain.Scope{Company: "acme", Area: "fin"}, Expect: expecting(revision), Strand: true,
			})
			return err
		}})

	var unsettled *admin.UnsettledAttempts
	if !errors.As(results[0], &unsettled) || unsettled.Count != 1 {
		t.Fatalf("move = %v, want it to count the attempt it waited for", results[0])
	}
}
