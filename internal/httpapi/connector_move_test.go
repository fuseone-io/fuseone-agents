package httpapi

import (
	"errors"
	"testing"

	"github.com/fuseone/agents/internal/admin"
	"github.com/fuseone/agents/internal/domain"
	"github.com/fuseone/agents/internal/httpapi/openapi"
	"github.com/fuseone/agents/internal/ledger"
	"github.com/fuseone/agents/internal/settings"
	"github.com/fuseone/agents/internal/testdb"
	"github.com/fuseone/agents/internal/vault"
)

// Moving a connector instance (NT-020, part 2): the platform's act alone,
// against the revision read.

func connectorMoveRequest(ifMatch *string, body openapi.ConnectorInstanceMove) openapi.MoveConnectorInstanceRequestObject {
	return openapi.MoveConnectorInstanceRequestObject{
		Name: "edge", Body: &body, Params: openapi.MoveConnectorInstanceParams{IfMatch: ifMatch},
	}
}

func toFin() openapi.ConnectorInstanceMove {
	return openapi.ConnectorInstanceMove{
		ScopeKind: openapi.ConnectorScopeKindArea, Company: ptr("acme"), Area: ptr("fin"), Strand: ptr(true),
	}
}

func TestMoveConnectorInstance_reachesTheMoveAsSent(t *testing.T) {
	t.Parallel()
	spy := &connectorInstanceSpy{}
	resp, err := NewServer(ledger.NewMemory(), "test").WithConnectorInstances(spy).
		MoveConnectorInstance(as(domain.RoleCurator), connectorMoveRequest(ptr(string(fakeRevision)), toFin()))
	if err != nil {
		t.Fatalf("MoveConnectorInstance: %v", err)
	}
	if _, ok := resp.(openapi.MoveConnectorInstance204Response); !ok {
		t.Fatalf("response = %T, want 204", resp)
	}
	m := spy.moved
	if m.Name != "edge" || m.ToKind != settings.ScopeArea || m.To != (domain.Scope{Company: "acme", Area: "fin"}) ||
		!m.Strand || !m.Expect.Present() || m.By != "usr_ana" || m.Audit != adminScope {
		t.Fatalf("move = %+v", m)
	}
}

func TestMoveConnectorInstance_isThePlatformsAlone_andNeedsIfMatch(t *testing.T) {
	t.Parallel()
	spy := &connectorInstanceSpy{}
	server := NewServer(ledger.NewMemory(), "test").WithConnectorInstances(spy)
	resp, err := server.MoveConnectorInstance(grantedAt(domain.RoleAdmin, cx), connectorMoveRequest(ptr(string(fakeRevision)), toFin()))
	if _, ok := resp.(openapi.MoveConnectorInstance403ApplicationProblemPlusJSONResponse); err != nil || !ok {
		t.Errorf("an area's admin = %T, %v; want 403", resp, err)
	}
	resp, err = server.MoveConnectorInstance(as(domain.RoleCurator), connectorMoveRequest(nil, toFin()))
	if _, ok := resp.(openapi.MoveConnectorInstance428ApplicationProblemPlusJSONResponse); err != nil || !ok {
		t.Errorf("no If-Match = %T, %v; want 428", resp, err)
	}
	if spy.moved.Name != "" {
		t.Errorf("a refused request reached the store: %+v", spy.moved)
	}
}

func TestMoveConnectorInstance_answersEachRefusal(t *testing.T) {
	t.Parallel()
	for name, one := range map[string]struct {
		err  error
		want func(openapi.MoveConnectorInstanceResponseObject) bool
	}{
		"stale": {&domain.StaleError{Current: "v1-now"}, func(r openapi.MoveConnectorInstanceResponseObject) bool {
			_, ok := r.(openapi.MoveConnectorInstance412ApplicationProblemPlusJSONResponse)
			return ok
		}},
		"unknown": {admin.ErrConnectorInstanceUnknown, func(r openapi.MoveConnectorInstanceResponseObject) bool {
			_, ok := r.(openapi.MoveConnectorInstance404ApplicationProblemPlusJSONResponse)
			return ok
		}},
		"target":   {admin.ErrMoveTargetInvalid, isMove400},
		"shared":   {admin.ErrMoveSharedAreas, isMove400},
		"bindings": {admin.ErrMoveBreaksBinding, isMove400},
		"attempts": {&admin.UnsettledAttempts{Count: 3}, func(r openapi.MoveConnectorInstanceResponseObject) bool {
			c, ok := r.(openapi.MoveConnectorInstance409ApplicationProblemPlusJSONResponse)
			return ok && deref(c.Type) == string(CodeUnsettledAttempts) && deref(c.Attempts) == 3
		}},
		"stranded": {&admin.MoveStrandsAgents{Agents: []admin.StrandedAgent{{Agent: "agt", Scope: cx}}},
			func(r openapi.MoveConnectorInstanceResponseObject) bool {
				c, ok := r.(openapi.MoveConnectorInstance409ApplicationProblemPlusJSONResponse)
				return ok && deref(c.Type) == string(CodeMoveStrandsAgents) && len(deref(c.Agents)) == 1
			}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			spy := &connectorInstanceSpy{moveErr: one.err}
			resp, err := NewServer(ledger.NewMemory(), "test").WithConnectorInstances(spy).
				MoveConnectorInstance(as(domain.RoleCurator), connectorMoveRequest(ptr(string(fakeRevision)), toFin()))
			if err != nil || !one.want(resp) {
				t.Fatalf("response = %T %+v, %v", resp, resp, err)
			}
		})
	}
	// What is not a refusal is an error, never a 400.
	spy := &connectorInstanceSpy{moveErr: errors.New("connection reset")}
	if _, err := NewServer(ledger.NewMemory(), "test").WithConnectorInstances(spy).
		MoveConnectorInstance(as(domain.RoleCurator), connectorMoveRequest(ptr(string(fakeRevision)), toFin())); err == nil {
		t.Fatal("a database error was answered as a refusal")
	}
}

func isMove400(r openapi.MoveConnectorInstanceResponseObject) bool {
	_, ok := r.(openapi.MoveConnectorInstance400ApplicationProblemPlusJSONResponse)
	return ok
}

// Journeyed from the handler to the database through the real store: the
// instance is moved, read back at the target under the revision the move
// answered, and gone from where it was.
func TestMoveConnectorInstance_journeyThroughTheStore(t *testing.T) {
	pool := testdb.Isolated(t)
	if _, err := pool.Exec(t.Context(), `
		insert into companies (company_id, name) values ('acme', 'Acme') on conflict do nothing;
		insert into scopes (company_id, area_id, label) values ('acme', 'cx', 'CX'), ('acme', 'fin', 'Finance')
		on conflict do nothing`); err != nil {
		t.Fatalf("register the areas: %v", err)
	}
	v, err := vault.New(make([]byte, 32), "test")
	if err != nil {
		t.Fatalf("vault: %v", err)
	}
	server := NewServer(ledger.NewMemory(), "test").
		WithConnectorInstances(admin.NewConnectorInstances(pool, settings.NewStore(pool, v)))
	if resp, err := server.PutConnectorInstance(as(domain.RoleCurator), sharedPut(nil, nil)); err != nil || !is204(resp) {
		t.Fatalf("store edge = %T, %v", resp, err)
	}
	read := func(area string) (openapi.GetConnectorInstanceResponseObject, error) {
		return server.GetConnectorInstance(as(domain.RoleCurator), openapi.GetConnectorInstanceRequestObject{
			Name:   "edge",
			Params: openapi.GetConnectorInstanceParams{ScopeKind: openapi.ConnectorScopeKindArea, Company: ptr("acme"), Area: ptr(area)},
		})
	}
	before, _ := read("cx")
	etag := before.(openapi.GetConnectorInstance200JSONResponse).Headers.ETag

	resp, err := server.MoveConnectorInstance(as(domain.RoleCurator), connectorMoveRequest(&etag, toFin()))
	moved, ok := resp.(openapi.MoveConnectorInstance204Response)
	if err != nil || !ok {
		t.Fatalf("move = %T %+v, %v", resp, resp, err)
	}
	after, err := read("fin")
	got, ok := after.(openapi.GetConnectorInstance200JSONResponse)
	if err != nil || !ok || got.Headers.ETag != moved.Headers.ETag || !got.Body.HasToken {
		t.Fatalf("read at fin = %T %+v, %v; want it there under %s, with its token", after, after, err, moved.Headers.ETag)
	}
	if gone, _ := read("cx"); func() bool {
		_, ok := gone.(openapi.GetConnectorInstance404ApplicationProblemPlusJSONResponse)
		return !ok
	}() {
		t.Errorf("cx still answers %T", gone)
	}
}
