# NT-025 — A change process proportional to risk

Accepted · 2026-12-20 · about how this repository is changed, not about the
product. Off the documentation site on purpose, like NT-002. In force from the
merge of the pull request that adopts it; the rules live in the "Change
process" section of `CLAUDE.md`.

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
  note, an amendment and several deliveries. The list shipped in 0.163.0 held
  at most 100 clients. The amendment describes a realm with more than 400.
  A trial at that scale could have exposed the mismatch sooner.
- **Review rounds that found real defects.** #550 filtered the Integrations
  lists by the active scope. The first version also filtered the data that
  editors read, so the egress dialog and the vault picker lost rows. Review
  caught that, and a lighter process must not lose it.

The aim is to get a usable change in front of a person sooner while keeping
the review that protects each guarantee.

## Three tiers

Classify a change by what it could break. The lists below give examples.
The highest applicable tier wins, including when a change reaches a
guarantee through a dependency, a test or the console. Split a pull request
only if the part that ships first works safely on its own.

### Tier A — guarantees

Use Tier A whenever a change could affect a guarantee. This includes:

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
- compatibility across versions, including rollback floors and data an older
  binary reads;
- what a person authorises in the console, including the versions covered
  by a tool classification and the actions covered by a batch approval;
- disclosure, retention and erasure of data, including logs and exports;
- the controls that protect these guarantees, including required checks,
  review rules, build and release permissions, signing and deployment.

Keep today's process. Review the design note before code. Use TDD, sabotage
each new guard, test contention where there is concurrency and plan the
rollout. The reviewer approves each head before it is pushed.

A note for a new capability first describes who acts, on how many things
and how often. If that is unknown, design a small first delivery under the
same Tier A rules. Use what a person learns from it to design the rest.

### Tier B — behaviour

Tier B covers behaviour that leaves guarantees intact. Examples include
display filters, manual updates, translations and read-only fields that
expose no new data to a caller. Check reach and data flows before treating
a new read tool this way.

Runtime dependency updates start at B. For example, #501 updated the router
shipped with the console. As with any change, use A if the update can affect
a guarantee.

Use TDD for new behaviour. The pull request describes who acts, where,
what changes for them and what stays the same. No design note is required.

Review the pull request once in full. A defect blocks merge until the
reviewer checks the fix and, for a behaviour change, its regression test.
This check covers just the correction. Review any new scope added later
or split it into a separate pull request. Other findings become follow-ups.

Aim for the smallest usable version in the next approved release. Let real
use guide further work.

### Tier C — maintenance

Tier C requires unchanged behaviour and unchanged protections. Examples
include typo fixes, development tooling updates, refactors and stabilising
a test while preserving its assertions and coverage. Changing a CI job's
display text can qualify. Dropping a required test is Tier A.

Review is optional. The author explains why the change qualifies. Whoever
approves the merge checks that reason and the CI result.

## Who decides the tier

The author picks a tier before writing code, checks it before each push and
records it with the reason in the pull request. Once this process is adopted,
B and C can be pushed without prior review. For a bot pull request, the
maintainer taking it on assigns the tier before proceeding. The reviewer
may raise the tier and never lowers it. When in doubt, use the higher tier.

If the risk rises, pause the change, update its tier and meet the higher
requirements before proceeding. If a planned addition needs A, review its
design before implementing it. If already written, flag the gap for the
reviewer and agree how to rework it before any further push or merge.

In #550, filtering rows for display was B. Limiting `sharedWith` to areas
the caller configures was A. So was clearing a choice when the console
showed a version the person had yet to judge. Together they make #550 A.

Every tier needs green CI for the final head against the current `main`
before merge. Recheck an old branch against the current base as in #501.

## What does not change

- The non-negotiable rules in `CLAUDE.md` still apply, including TDD,
  the immutable ledger, one writer per run, no effect outside the Gate
  and no secrets. The rules in `web/CLAUDE.md` still apply to the console.
- Merging, cutting a release, bumping the platform and deploying each need
  their own explicit approval.
- A release changelog cut goes through a pull request.

## Measuring it

Each pull request carries one label, `tier:A`, `tier:B` or `tier:C`. Group
by final tier. Use the original first commit time from the pull request,
the merge time and the publication time of the first release whose tag
contains the merged commit. Save the start time before a squash or rebase
can lose it. Count merged changes still awaiting release separately.
Measure site-only changes against site publication and keep repository-only
changes out of release timings.

Before adoption, classify a comparable sample of recent changes by the same
rules. Compare median time from first commit to merge and from merge to
publication before and after adoption. Check time from first commit to
publication too. Report sample sizes, reverts and defects found after
merge. If time to publication for B does not fall, revisit the process.

This covers the process only. A measure of friction inside the product, such
as approval parks per run, is a separate item.

### Baseline

The sample covers the last 30 pull requests merged into `main` through
`d7640fd2` (16–20 December 2026, São Paulo time). In merge order these were
#525 through #552, then #501 and #554. The tiers were assigned retrospectively
under the rules above. #501 is the reference for Tier B and #550 for Tier A.

- **First commit** is the earliest author date among the pull request's
  commits, which survives a rebase. Work done before the first commit is not
  counted.
- **Publication** is the publication of the first release whose tag contains
  the merged commit. For a design note, which reaches readers through the
  documentation site, it is the end of the site's publish run.

| Tier | Changes | First commit → merge | Merge → publication | First commit → publication |
|---|---|---|---|---|
| A | 19 (14 in a release, 5 on the site) | 1.2 h | 0.5 h | 2.5 h |
| B | 2 | #535: 0.4 h; #501: 19.6 d | #535: 6.4 h; #501: awaiting release | #535: 6.8 h |
| C | 9 (8 changelog cuts, 1 repository only) | 0.2 h | 0.3 h (8) | 0.5 h (8) |

Times are medians. Tier B has too few changes for a median, so both are
listed. Compare them one by one until the group has at least ten.

**Awaiting release:** #501, merged 2026-12-20.
**Repository only, out of release timings:** #554.
**Reverts:** none.

**Defects found after merge:**

- In a change of the sample: one. The Keycloak connector of NT-021 (#531 to
  #533, Tier A) shipped a managed list of at most 100 clients. Real use of
  0.163.0 found it unusable for a larger realm, and #536 and #537 replaced
  it.
- Fixed inside the sample, introduced before it:
  - announcements heard twice with more than one worker replica (#528);
  - an MCP server's `ETag` that did not name where it is stored (#525);
  - Integrations not following the active scope, and rulings for versions
    nobody was shown (#550);
  - connector instance names cut short on their cards (#535, from #496 and
    #502).

What the baseline says:

- Almost two thirds of the sample is Tier A by these rules. The process
  change can only speed up the rest.
- A release was cut within hours of most merges, so merge → publication
  mostly measures that habit, not review.
- The later a change merged, the less time anyone had to find its defects.
  Later comparisons should allow the same exposure.
- The 19.6 days for #501 run from the first commit to merge. The first human
  event on the pull request timeline was the merge. These data cannot
  separate time waiting for attention from time spent in review.

| PR | Tier | Why | Ships in | First commit → merge | Merge → publication |
|---|---|---|---|---|---|
| #554 | C | a proposal; changes no control | repository only | 0.6 h | — |
| #552 | C | changelog cut | 0.168.0 | 0.1 h | 0.2 h |
| #551 | A | what a ruling records | 0.168.0 | 0.8 h | 0.4 h |
| #550 | A | reach; what a person classifies | 0.168.0 | 1.8 h | 0.6 h |
| #549 | C | changelog cut | 0.167.0 | 0.2 h | 0.3 h |
| #548 | A | what a person classifies | 0.167.0 | 0.4 h | 0.5 h |
| #547 | A | design note for A | site | 0.3 h | 0.0 h |
| #546 | C | changelog cut | 0.166.0 | 0.1 h | 0.3 h |
| #545 | A | what a run may call | 0.166.0 | 10.1 h | 0.5 h |
| #544 | A | what the model is offered | 0.166.0 | 0.8 h | 10.7 h |
| #543 | A | design note for A | site | 0.4 h | 0.0 h |
| #542 | C | changelog cut | 0.165.0 | 0.2 h | 0.3 h |
| #541 | A | an effect on Slack | 0.165.0 | 2.0 h | 0.5 h |
| #540 | A | the Gate | 0.165.0 | 2.5 h | 1.3 h |
| #539 | A | design note for A | site | 1.5 h | 0.0 h |
| #538 | C | changelog cut | 0.164.0 | 0.1 h | 0.4 h |
| #537 | A | reach of a write connector | 0.164.0 | 5.5 h | 0.5 h |
| #536 | A | design note for A | site | 0.4 h | 0.0 h |
| #535 | B | layout of a console card | 0.164.0 | 0.4 h | 6.4 h |
| #534 | C | changelog cut | 0.163.0 | 0.1 h | 0.9 h |
| #533 | A | mandates and a write connector | 0.163.0 | 2.1 h | 1.1 h |
| #532 | A | effects behind a decision | 0.163.0 | 2.5 h | 3.5 h |
| #531 | A | a credentialed connector | 0.163.0 | 5.6 h | 6.3 h |
| #530 | A | design note for A | site | 1.1 h | 0.0 h |
| #529 | C | changelog cut | 0.161.0 | 0.2 h | 0.2 h |
| #528 | A | one owner per sweep | 0.161.0 | 1.2 h | 2.3 h |
| #527 | C | changelog cut | 0.160.0 | 0.2 h | 0.3 h |
| #526 | A | an effect on Slack | 0.160.0 | 0.5 h | 0.5 h |
| #525 | A | reach | 0.160.0 | 0.9 h | 0.9 h |
| #501 | B | runtime dependency of the console | awaiting release | 19.6 d | — |

## Where it lands

1. A repository-wide "Change process" section in `CLAUDE.md`, with the tiers
   and the rule for who decides, linked from `web/CLAUDE.md`.
2. A pull request template that asks for the tier and its reason.
3. The labels `tier:A`, `tier:B` and `tier:C` on the repository.

The adoption itself is Tier A, because it changes the review rules. It went
through today's process, including review of each head before a push.

## Decisions

1. **Tier A is decided by the guarantee, not the package.** The list gives
   examples. It names consent in the console, data protection and the
   controls of delivery beside the platform's own guarantees.
2. **Tier B gets one full review of the pull request.** A defect blocks merge
   until the reviewer checks the fix and, for a behaviour change, its
   regression test. New scope gets its own review.
3. **Runtime library updates start at Tier B**, and move to A when they could
   affect a guarantee.
4. **This note stays off the documentation site.**
