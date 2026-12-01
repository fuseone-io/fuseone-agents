# NT-020 — A connector shared with other areas, and moved between scopes

Status: proposed · 2026-11-30 · extends [NT-019](NT-019-integrations-per-area.md) and
[NT-009](NT-009-governed-connectors.md)

## What this is

A connector instance is stored at exactly one scope, and that scope is fixed when the
instance is created:

- the instance's tools reach the runs of that scope and of the scopes below it;
- the scope cannot be edited afterwards;
- there is no way to move the instance to another scope.

That leaves two gaps:

1. **Some areas, not all.** An instance stored at an area reaches that area alone. One
   stored at the company reaches every area of the company. Nothing reaches two areas out
   of five.
2. **A mistake in the scope stays.** Fixing it means removing the instance and creating
   it again. The token is entered again, and the tools are gone in between.

This note adds two things:

- **Areas with access:** a list of the company's other areas that also use an
  area-scoped instance's tools. It can be edited at any time.
- **Move:** a platform-only operation that stores an instance at another scope, in any
  direction.

**Who does what.**
- A person holding `provider:write` on the instance's scope (the area's `admin` or
  `curator`) edits its areas with access, in the console or through the API.
- The platform's administration moves an instance.
- The areas with access only use the tools: they do not configure the instance.
- Nothing here is done by an agent.

## Decided by Kleber on 2026-11-30

- **Same company only.** The areas with access are areas of the instance's own company.
  The barrier between companies stays where it is.
- **The origin decides.** Whoever configures the instance adds or removes areas. An area
  with access is not asked to accept.
- **A result belongs to the run.** When a run in area A uses an instance stored in area B,
  what the tool returns is A's run's data.
- **Move in any direction, by the platform alone.** Installation, company and area, either
  way, only through the platform's administration, as moving an MCP server is today.
- **A shared instance is shared with its authority, not with its Vault.** A SQL or Gravitee
  instance is found by its reach against the run. Its Vault is resolved by that instance's
  origin, and the binding is checked again at run time on the conditions
  `ValidateBindings` applies. An area with access receives only the capability the tool
  wraps, never access of its own to the Vault (see [Bindings](#bindings-an-instance-shared-is-shared-with-its-authority)).

## How it works today

| Concern | Where | What it does |
|---|---|---|
| Where an instance is stored | `connectorScopes`, `internal/admin/connectors.go:41` | One scope kind with its company and area. The name is unique across every scope, so storing the same name elsewhere answers 409 `NameTaken` |
| Where a tool belongs | `Layer.Scope`, `internal/connectortools/scope.go:15` | A native connector tool answers its instance's scope, one `domain.Scope` |
| Whether a run may use it | `checkScope`, `internal/gate/checks.go:62` | Stops a call when `ToolScope.Contains(runScope)` is false |
| Which tools a scope offers | `readerReach`, `internal/httpapi/reader_target.go:60` | Keeps a tool when its runtime scope contains the target |
| Who sees and edits the row | `rowListing`, `internal/httpapi/connector_scope_auth.go` | Editable where `mayConfigure` holds. Listed, read-only, where the caller's scope inherits the row. Never listed for a sibling area |
| Labels on a result | `domain.ScopeLabels`, `internal/domain/labels.go:104` | Scope labels come from the run's trigger and from memory. A tool's result carries no scope label of its own |

The last row is why "a result belongs to the run" needs no change. The data barrier
(`checkDataBarrier`, `internal/gate/checks.go:90`) judges the labels a run carries
against the run's scope. A connector result adds none of the instance's scope to those
labels.

Connector tools carry no curator rulings. Their effect comes from the operation's
definition (`operationEffect`, `internal/connectortools/catalog.go:105`). Moving an
instance therefore leaves no rulings behind. That is unlike an MCP server, whose owner's
rulings sit at its scope, which is why NT-019 moves a server out of the installation
only.

## Part 1 — Areas with access

### The field

`sharedWith`: a list of area ids, stored in the instance's value next to its
configuration. It is not secret. It is valid only on an instance stored at an area that
is not a Vault, and every entry must be:

- a registered area of the same company, written as stored (`realScope`);
- not the instance's own area;
- listed once.

A non-empty list is refused with 400 in these cases:

- the instance is stored at the company or the installation, where the list adds nothing;
- the instance is a Vault. A Vault is a credential source: SQL and Gravitee instances
  reach it through their bindings, and it also offers tools of its own, such as
  `vault.<instance>.write_secret` (`internal/connectortools/layer_test.go`). Sharing it
  would hand another area a credential source directly, which the decision on bindings
  rules out: a Vault is never shared. A reader of release 1 ignores a list stored on one.

### Reach, as a value of its own

Reach is the origin and the areas with access, carried together as one value, say
`domain.ToolReach{Origin, Shared}`:

- `Reaches(run)` holds when the origin contains the run's scope, or one of the shared areas
  does;
- a tool with no areas with access has `Shared` empty, and `Reaches` is then exactly
  today's `Origin.Contains(run)`.

`Layer.Scope` keeps answering the origin. Next to it, the layer answers the reach of a
tool, and every check that judges reach today takes the reach instead of a bare scope:

| Check | Where | Change |
|---|---|---|
| The Gate | `checkScope`, `internal/gate/checks.go:62` | `gate.Request` carries the reach; the check asks `Reaches(r.Scope)` |
| The layer's own reservation | `Layer.Reserve`, `internal/connectortools/layer.go:318` | Repeats the check with the same `Reaches`, so a call the Gate allowed is not refused here, and the reverse |
| The tools a scope offers | `readerReach`, `internal/httpapi/reader_target.go:60` | Keeps a tool when its reach includes the target |
| Publication | The catalogue kept for the agent's scope (NT-019 §Enforcement) | Built from the same reach, so an agent of an area with access may name the tools |
| Who sees the row | `rowListing`, `internal/httpapi/connector_scope_auth.go` | Curators of an area with access see the instance, read-only |

**Recorded for replay.** The Gate's step records where the tool belonged in
`GateDecidedPayload.ToolScope` (`internal/domain/payload.go:232`), and the replay asks the
Gate again from that alone (`recordedToolScope`, `internal/replay/replay.go:237`). A run
allowed through a shared area would replay as stopped.

The step therefore also records the shared areas as they were at the decision, in
`ToolShared []RecordedScope` (ids only, omitted when empty). The replay rebuilds the reach
from both fields. A step written before this has no `ToolShared` and decodes as a reach of
its origin alone.

Judging the scope check by the reach changes what the built-in checks mean, so their version
moves from `builtin/v7` to `builtin/v8` (`policyVersion`, `internal/gate/gate.go`). A
decision recorded under `builtin/v7` names other checks, and the replay reports it as not
comparable instead of asking today's Gate. Old and new binaries never present the same
identity for decisions that could differ.

### Bindings: an instance shared is shared with its authority

A SQL instance and a Gravitee instance reach their credential through a Vault instance
they are bound to:

- **when saved,** `ValidateBindings` (`internal/connectortools/sql_config.go:133`) requires
  the Vault's scope to contain the binder's own scope (`boundVault`, line 169);
- **when run,** `CredentialResolver.Resolve` (`internal/connectortools/credential.go:183`)
  looks up both the SQL instance and its Vault by the run's scope (`oneInstance`, line 262).

Shared as it stands, a SQL instance would be offered in area A and then fail when run
there, because the Vault, stored in B, does not cover A.

**Decided:** the binding is resolved from the bound instance's origin, not from the run's
scope.
- The SQL or Gravitee instance itself is looked up by reach: it must reach the run.
- Its Vault is looked up by the SQL instance's origin, the same rule `ValidateBindings`
  already applies when the binding is saved.
- At run time the binding is checked again on the conditions `ValidateBindings` applies:
  a Vault disabled, tokenless or ambiguous since it was saved refuses the call.
- So sharing an instance shares the authority its origin configured for it, and the Vault
  is never shared on its own.

Rejected: requiring every bound Vault to reach every area with access. It would widen the
Vault, a credential source, to each area just to make one query reachable, and an area
added to the SQL instance would silently need the Vault widened too.

### Writing it

- `PUT /admin/integrations/connectors/instances/{name}` accepts `sharedWith`.
- Omitting it keeps what is stored, as with the token. An empty list removes every area.
- The list a write keeps is judged as the list it sends. Changing a shared instance into a
  Vault while omitting `sharedWith` is refused: otherwise the Vault would hold the list out
  of sight, and it would come back if the connector changed again. Sending an empty list is
  accepted.
- Only a caller who may configure the instance's own scope writes it. An area with access
  cannot add or remove itself.
- The trail records the areas added and removed, as ids (`sharedAdded`, `sharedRemoved`).
- **Removing an area is refused on the server, not only confirmed in the console.** A PUT
  that removes an area where published agents name the instance's tools answers 409
  `fuseone:move-strands-agents`, listing them, unless the body says `strand: true`. That
  is the same rule as a move, and it holds for the API and Terraform as for the console.
- The agents are found by the tools of the stored connector and of the written one. The
  PUT may change the connector under the same name, and an agent of a removed area names
  the stored connector's tools.
- Each area is judged three times: its form before the transaction
  (`connectortools.ValidateSharedWith`), its registration inside it, and, for the areas
  removed, the agents above, read in the same transaction.
- **Unsettled Gravitee attempts are not checked by release 2.**
  - A Gravitee attempt is settled by resolving the instance from the run's scope it
    recorded (see the move's attempts row). After its area is removed, it no longer
    resolves.
  - It is rescheduled until its deadline and then marked for attention (`manual`), like any
    attempt whose instance stops resolving.
  - Counting the attempts at the write would not close this. A worker keeps the old reach
    for up to 30 seconds, and the accept path creates an attempt before it resolves the
    current authority, so an attempt can be created right after the count.
  - A real refusal needs one fence shared by creating an attempt and removing an area, the
    same fence the move needs (see [The attempt fence](#the-attempt-fence)). Release 3
    ships it, and from then on the PUT refuses the removal, 409
    `fuseone:unsettled-attempts`, strand or not.

**When a change takes effect.**
- Publication and the tool listing read the store, so they see it at once.
- A worker loads connector instances every 30 seconds (`connectorRefresh`,
  `cmd/agentd/connectors.go:11`). The Gate and `Layer.Reserve` run in the worker, so they
  apply a change after that worker's next refresh, within 30 seconds.
- That is the guarantee stated in the console and here. No synchronous invalidation is
  added.

### Console

An instance card offers "Areas with access" when the instance is stored at an area, is not
a Vault, and the caller may configure it. It opens a dialog with one checkbox per area. The
list is edited apart from the connector's form, so it stays editable after saving, unlike the
scope.

- The dialog reads the instance's detail and writes it back unchanged with the new list,
  under the revision it read. Its form mounts only once that read has landed, and again
  for each revision, so a detail cached from an earlier opening never pairs with a newer
  ETag. A test sends a stored detail back through JSON and checks
  that the revision does not move, so the write changes nothing but the list.
- The areas come from `GET /admin/integrations/connectors/shareable-areas?company=&area=`:
  every other registered area of the company, by id and label. It answers whoever
  configures connectors at that area. `GET /admin/scopes` would not do, because it lists
  only the areas the caller holds a grant in, and an area's administrator holds none in its
  siblings. Kleber chose this on 2026-11-30: an area's administrator sees its siblings'
  ids and labels, and nothing else about them.
- A 409 that strands agents lists them, and the write goes ahead only once somebody ticks
  "remove anyway", which sends `strand: true`.
- An instance listed read-only because it is shared with the caller's area is labelled
  "Shared with your area", not "From the company".

## Part 2 — Moving an instance

**The door.** `POST /admin/integrations/connectors/instances/{name}/move`:

- body `{scopeKind, company, area, strand}`;
- `If-Match` required;
- only the platform's administration may use it (`provider:write` at `adminScope`).

Any direction is allowed. The target is the installation (with `company` and `area`
empty), a registered company, or a registered area of a company.

**What it refuses, before writing anything:**

| Refused | Answer |
|---|---|
| A stale `If-Match` | 412 |
| A target that is not the installation, a registered company or a registered area, a target written in another form (`realScope`), or the current scope | 400 `fuseone:invalid-input` |
| Areas with access the target cannot keep: any, when the target is not an area; areas of another company; the target area itself | 400, naming them. The request clears or edits the list first |
| A set of instances that would no longer validate: the moved instance's own bindings, and every SQL or Gravitee instance bound to it when it is a Vault, judged by `ValidateBindings` against the configuration as it would be after the move | 400, naming the binding that breaks |
| Unsettled Gravitee attempts the moved instance would no longer reach | 409, naming how many. They settle, or are abandoned, first |
| Published agents that use the instance's tools and would no longer reach them, unless the request says `strand: true` | 409 `fuseone:move-strands-agents`, listing the agent ids and scopes |

On the bindings row: the search for stranded agents looks at the agents that name the
moved instance's own tools. Moving a Vault can break every SQL and Gravitee instance
bound to it, and the agents that use those instances' tools are not among the ones that
search finds. `ValidateBindings` over the whole set after the move is what catches that.

On the attempts row: a Gravitee attempt records the run's scope it was made for
(`internal/connectortools/gravitee_attempt_postgres.go:190`), and settling it resolves the
instance and its Vault by that scope (`access.Resolve`,
`internal/connectortools/gravitee_reconcile.go:118`). That scope belongs to the run and
is not rewritten by a move. The move only checks that the instance, at its new place,
still reaches every unsettled attempt's scope, and refuses otherwise.

**Console.** Kleber chose on 2026-12-01 to ship a console door with the move. An instance
card offers "Move to…" to the platform's administration alone, the same people the endpoint
admits.

- The dialog reads the instance when it opens and moves it against that revision. Its form
  mounts only once that read has landed, and stays through later reads: a refusal reads the
  instance again, and what it said must outlive that read.
- The target is the installation, a company or one of its areas, chosen from what is
  registered.
- A 409 that strands agents lists them, and the move goes ahead only once somebody ticks
  "move anyway". The tick is forgotten when the target changes.
- Unsettled attempts are said, with their count, and offer no way past them.

### The attempt fence

Counting unsettled attempts at a write is a snapshot. It proves nothing about an attempt
created a moment later by a worker that still holds the old reach (up to 30 seconds), and
the accept path creates the attempt before it resolves the current authority
(`claimTicket`, `internal/connectortools/gravitee_accept.go:131`). The write and the
attempt therefore meet on one row: the instance's own row in `settings`.

**Where an attempt is created.** `ClaimExecutionWithAttempt`
(`internal/ticket/postgres_execution.go:96`) inserts the attempt in the ticket's
transaction.

- The guard runs only on the path that creates the first attempt: after the idempotent
  branch that returns an attempt already stored, and before the claim and the insert. A
  retry of an attempt already durable still finds it after a move or a removal, because
  the attempt exists and is settled through its own scope.
- The guard is required on that path. The input carries it, the store refuses an input
  without one, and there is no value that turns the fence off.
- The ticket package does not know connectors. The guard is a function that runs inside the
  transaction, and `connectortools` supplies it. It:
  1. locks the instance's row `for share`, by kind and name (an instance's name is unique
     across scopes);
  2. decodes it, and checks that it is a Gravitee instance, enabled, whose stored reach
     reaches the call's scope. `Instance.Reach()` alone looks at neither the connector nor
     `Enabled`, and a worker holding an old copy could otherwise create an attempt after
     the instance was disabled or replaced.
- What a refusal answers. Every refusal rolls back the claim: the ticket stays awaiting
  approval and nothing is inserted.

| What the locked row says | The call answers |
|---|---|
| The reach does not reach the call's scope | `connector_out_of_scope` |
| No row, another connector, or disabled | `connector_snapshot_changed`, as every other change of authority at claim time today |
| A database or decode error | The error, propagated |

**Where an area leaves.** The PUT upserts the row and the move deletes it, so both hold the
row's exclusive lock until they commit. Then, in the same transaction, they count the
attempts the instance would no longer reach.

- Every attempt that is not settled counts, `manual` included. Reconciling a manual attempt
  also resolves the instance by the attempt's scope (`reconcileManual`,
  `internal/connectortools/gravitee_reconcile.go`).
- The count is indexed. `governed_external_attempts` has only the due index (`0076`), and
  settled and manual attempts accumulate. A count by instance and scope would otherwise scan
  the table while holding the connector's exclusive lock. A new migration builds a partial
  index concurrently: `(instance_name, company_id, area_id) where not settled and
  attempt_kind = 'gravitee.accept_subscription'`. The migration is additive and moves no
  floor.

**Why that closes it**, under read committed:

- An attempt locked the row first: the write waits for it to commit, and its count then
  sees the attempt.
- The write locked the row first: the attempt's `for share` waits for the write to commit.
  It then reads the row as written and refuses an area that left. After a move it finds no
  row, because the new row is not in its snapshot, and refuses too.
- Lock order is the same in both: the attempt takes the ticket's row, then the instance's;
  the write takes only the instance's and reads attempts without locking them. There is no
  cycle.

**When it is a guarantee.** The fence and the PUT's refusal ship together in release 3.
While release 3 is rolling out, a worker still on release 2 creates attempts without the
guard, so the refusal is only a check. It becomes race-free once every replica runs
release 3. The move (release 4) ships after that.

**One transaction**, as the MCP move (NT-019 §Move):

1. take the name lock;
2. guard the old key and the new one;
3. read every connector instance, and judge the refusals above against the set as it would
   be after the move;
4. reveal the token at the old key;
5. delete the old row and insert the new one with the same value, `sharedWith` included,
   sealing the token again under the new key, because the sealed data names its scope;
6. record `connector_instance.moved` with both scopes.

## Releases

Readers before writers, as in NT-019.

1. **Readers.**
   - Every reach check reads `sharedWith`, and the Gate records `ToolShared`.
   - The PUT, the only writer of an instance's row (`WriteConnectorInstance`,
     `internal/admin/connector_write.go`), keeps the `sharedWith` it finds stored. Release 1
     cannot change the list, but it never drops it.
   - That is what makes release 1 a real floor. Only a binary older than release 1 ignores
     the field: the stored value is decoded with `json.Unmarshal`
     (`internal/connectortools/settings.go:98`), so it reads, and when it edits an instance
     it writes the value without `sharedWith`.
2. **Writers.** The PUT, the stranding refusal and the console write `sharedWith`.
   - Shipped after release 1 is on every replica.
   - From then on, never roll back below release 1.
3. **The attempt fence, and the attempts refusal on the PUT.**
   - Creating a Gravitee attempt locks the instance's row and checks it (see
     [The attempt fence](#the-attempt-fence)).
   - The PUT refuses removing an area with unsettled attempts there, 409
     `fuseone:unsettled-attempts`, strand or not.
   - One additive migration: the partial index the count reads, built concurrently.
   - The refusal is a guarantee only once every replica runs release 3.
   - No floor moves with it.
4. **Move.**
   - Ships after release 3 is on every replica, because it relies on the fence.
   - After a move, never roll back below release 3. Release 3 is a real floor: it keeps
     both the fence and the PUT's refusal, so going back to it never reopens the race.

Releases 1, 2 and 4 need no migration: the field lives in the instance's value, the ledger
field is new JSON in an existing payload, and a move only rewrites rows. Release 3 adds one
index, concurrently.

## Out of scope

- Areas of another company. The barrier between companies is unchanged.
- Sharing an MCP server, model provider or channel with other areas. The same field can
  follow for MCP servers, once this one has run in production.
- Egress policies. Who edits them stays the platform's administration; that question was
  left out on 2026-11-30.
