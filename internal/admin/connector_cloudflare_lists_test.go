package admin_test

import (
	"context"
	"slices"
	"testing"

	"github.com/fuseone/agents/internal/admin"
	"github.com/fuseone/agents/internal/connectortools"
	"github.com/fuseone/agents/internal/settings"
)

/*
A write that does not name a Cloudflare instance's extra lists keeps them.

A client that predates them — a console tab opened before the upgrade, a
script — sends the block list's fields and nothing else. Read as "no lists",
that save would silently drop the allow list somebody configured, and the
agents that use it would lose their tools at the next sweep. Naming lists,
an empty set included, replaces them.
*/
func TestWriteConnectorInstance_cloudflareListsOmitted_areKept(t *testing.T) {
	instances, _ := sharedFixture(t)
	partners := []connectortools.CloudflareList{
		{Name: "partners", ListID: "aaaa1111", Role: connectortools.CloudflareRoleAllow},
	}
	writeLists(t, instances, partners, false)

	writeLists(t, instances, nil, true)
	if got := storedLists(t, instances); !slices.Equal(got, partners) {
		t.Fatalf("after a write that named no lists = %+v, want %+v kept", got, partners)
	}

	writeLists(t, instances, nil, false)
	if got := storedLists(t, instances); len(got) != 0 {
		t.Fatalf("after a write that named an empty set = %+v, want none", got)
	}
}

// The lists kept are judged with the write: a block list moved onto the
// allow list's id would make the allow list write into the blocking one.
func TestWriteConnectorInstance_keptCloudflareLists_areValidatedAgain(t *testing.T) {
	instances, _ := sharedFixture(t)
	writeLists(t, instances, []connectortools.CloudflareList{
		{Name: "partners", ListID: "aaaa1111", Role: connectortools.CloudflareRoleAllow},
	}, false)

	instance := cloudflareInstance()
	instance.Cloudflare.ListID = "aaaa1111"
	token := "cf-token"
	if _, err := instances.WriteConnectorInstance(context.Background(), admin.ConnectorWrite{
		By: "usr_ana", ScopeKind: settings.ScopeArea, Scope: sharedOrigin,
		Instance: instance, Token: &token, KeepCloudflareLists: true,
	}); err == nil {
		t.Fatal("a block list on the kept allow list's id was stored")
	}
}

func writeLists(
	t *testing.T, instances *admin.ConnectorInstances, lists []connectortools.CloudflareList, keep bool,
) {
	t.Helper()
	instance := cloudflareInstance()
	instance.Cloudflare.Lists = lists
	token := "cf-token"
	if _, err := instances.WriteConnectorInstance(context.Background(), admin.ConnectorWrite{
		By: "usr_ana", ScopeKind: settings.ScopeArea, Scope: sharedOrigin,
		Instance: instance, Token: &token, KeepCloudflareLists: keep,
	}); err != nil {
		t.Fatalf("write: %v", err)
	}
}

func storedLists(t *testing.T, instances *admin.ConnectorInstances) []connectortools.CloudflareList {
	t.Helper()
	return storedCloudflare(t, instances).Lists
}

func storedCloudflare(t *testing.T, instances *admin.ConnectorInstances) connectortools.CloudflareConfig {
	t.Helper()
	all, err := instances.ConnectorInstances(context.Background())
	if err != nil {
		t.Fatalf("ConnectorInstances: %v", err)
	}
	for _, instance := range all {
		if instance.Name == "edge" {
			return instance.Cloudflare
		}
	}
	t.Fatal("the instance is not stored")
	return connectortools.CloudflareConfig{}
}

// The list size is kept the same way: a console that predates it would
// otherwise put a raised size back to the default on its next save, and a
// list past ten thousand would stop being readable.
func TestWriteConnectorInstance_cloudflareMaxEntriesOmitted_isKept(t *testing.T) {
	instances, _ := sharedFixture(t)
	write := func(maxEntries int, keep bool) {
		t.Helper()
		instance := cloudflareInstance()
		instance.Cloudflare.MaxEntries = maxEntries
		token := "cf-token"
		if _, err := instances.WriteConnectorInstance(context.Background(), admin.ConnectorWrite{
			By: "usr_ana", ScopeKind: settings.ScopeArea, Scope: sharedOrigin,
			Instance: instance, Token: &token, KeepCloudflareMaxEntries: keep,
		}); err != nil {
			t.Fatalf("write: %v", err)
		}
	}
	write(250000, false)

	write(0, true)
	if got := storedCloudflare(t, instances).MaxEntries; got != 250000 {
		t.Fatalf("after a write that named no size = %d, want 250000 kept", got)
	}
	write(0, false)
	if got := storedCloudflare(t, instances).MaxEntries; got != 0 {
		t.Fatalf("after a write that named the default = %d, want 0", got)
	}
}
