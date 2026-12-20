# NT-025 — A change process proportional to risk

Proposed · 2026-12-20 · about how this repository is changed, not about the
product. Off the documentation site on purpose, like NT-002.

## The problem

Every change in this repository goes through the same process, whatever it
can break. In practice that means:

- a design note, reviewed before any code;
- several review rounds on the head of the branch, each before a push;
- a sabotage pass that breaks each new guard to prove a test notices;
- a release cut through its own pull request, then a platform bump.

That weight is right where a mistake breaks a guarantee: the Gate, the
ledger, who may read or change what, and credentials. Elsewhere it makes the
path from an idea to its first real use long. That path is where the
expensive mistakes surface.

Two cases from this repository show both sides:

- **A note designed ahead of use.** NT-021 (Keycloak clients) went through a
  note, an amendment and several deliveries. Its managed-client list was
  sound on paper. It was unusable at the real number of clients, and that
  showed only in production use, after a release. More review would not have
  found it. Using a small version earlier would have.
- **Review rounds that found real defects.** #550 filtered the Integrations
  lists by the active scope. The first version also filtered the data that
  editors read, so the egress dialog and the vault picker lost rows. Review
  caught that, and a lighter process must not lose it.

So the proposal is not "review less". It is to make the weight of the process
follow what a change can break, and to get the riskless part of a change in
front of a person sooner.

## Three tiers

What a change touches decides its tier. When a change spans tiers, the
highest one wins. A part of a change that belongs to a higher tier can be
split into its own pull request, so it does not drag the rest up with it.

### Tier A — guarantees

Anything that can change what the platform lets happen, what it records, or
who may see or change something:

- the Gate, its checks and verdicts, approvals and standing mandates
  (`internal/gate`, `internal/standing`, `internal/policy`,
  `internal/autonomy`);
- the ledger, the fold, run ownership and fencing (`internal/ledger`,
  `internal/engine`, `internal/worker`);
- migrations, and anything that relies on a database invariant
  (`migrations/`);
- authentication, permissions and reach: what a principal may read or change
  (`internal/auth`, `internal/scope`, the `*_scope*.go` and `*_auth.go` doors
  in `internal/httpapi`, `tokens.go`);
- credentials and secrets (`internal/vault`, `internal/mcpauth`, OAuth);
- effects on outside systems and how they are classified (`internal/tools`
  classification, `internal/connectortools` writes, `internal/egress`,
  `internal/netguard`);
- compatibility across versions: rollback floors and data an older binary
  reads.

Process, as today: a design note reviewed before code, TDD, a sabotage pass
on each new guard, contention tests where there is concurrency, review rounds
until the reviewer approves the head, and a rollout plan.

One addition: a note for a new capability names the real shape of its use
before it designs (who acts, on how many things, how often). When that shape
is unknown, the first delivery is a small version that a person uses for
real, and the design waits for what that use shows.

### Tier B — behaviour

New behaviour that changes no guarantee: a console screen or a change to
one, a read-only field in the API, a display filter, a new read tool on an
existing connector, the manual, i18n.

Process:

- no design note. The pull request description says who acts and where, what
  changes for them, and what the change does not touch;
- TDD as always;
- one review of the pull request. A finding that is a defect blocks the
  merge. Anything else becomes a follow-up, not a new round;
- the smallest version a person can use goes out first, in the next release.
  The second delivery waits for that use.

### Tier C — maintenance

Dependency updates, documentation fixes, test flakes, refactors with no
change in behaviour, CI.

Process: CI green against the current `main`, then merge. A dependency
update that is older than recent changes to its area is checked against the
current `main` first; #501 was. Review only when the author asks for it.

## Who decides the tier

The author states the tier in the pull request description, with the paths
or behaviours that put it there. The reviewer may raise it, and never lowers
it. When in doubt, the higher tier applies.

A change that turns out to touch more than it seemed moves up when that is
found. #550 started as a display filter, Tier B. Adding `sharedWith` to the
instance list, limited to the areas the caller configures, decides what a
caller may read, which is Tier A. Under this note that part would have been
its own pull request.

## What does not change

- The non-negotiable rules in `CLAUDE.md`: TDD, the immutable ledger, one
  writer per run, no effect outside the Gate, no secrets.
- Merging, cutting a release, bumping the platform and deploying each need
  their own explicit approval.
- A release changelog cut goes through a pull request.

## Measuring it

Each pull request carries a `tier:A`, `tier:B` or `tier:C` label. From that
alone, GitHub gives two numbers per tier: time from the first commit to
merge, and time from merge to a release. If Tier B does not get faster, this
note has failed, and a later note says why.

This covers the process only. A measure of friction inside the product, such
as approval parks per run, is a separate item.

## Where it lands

On approval:

1. a "Change process" section in `CLAUDE.md`, with the three tiers and the
   rule for who decides;
2. a pull request template that asks for the tier and its reason;
3. the three labels on the repository.

## Decisions for the reader

1. Is the Tier A list right? It is written from the packages as they are
   today. Anything missing from it gets the lighter process.
2. Tier B gets one review of the pull request instead of a review of each
   head before a push. Is that acceptable for this repository?
3. Tier C merges without review. Should dependency updates to runtime
   libraries (not dev tooling) go to Tier B instead?
4. Should this note stay off the documentation site?
