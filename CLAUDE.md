# FuseOne Agents — Core Engineering Guidelines

Governed AI-agent platform, installed in the customer's environment.
Functional reference: [docs/PRD-001-fuseone-agents.md](docs/PRD-001-fuseone-agents.md).

**Scope of this file: the Go core** — `cmd/`, `internal/`, `migrations/`.
Frontend rules are in [web/CLAUDE.md](web/CLAUDE.md) and win inside `web/`.
The exception is the [change process](#change-process), which is
repository-wide.

**Language policy:** everything written down is in English — code, comments,
identifiers, commit messages and the documents in `docs/`. The repository is
public, and a document only half its readers can read is a document that does
not get reviewed. User-facing strings are the exception: they go through i18n,
pt-BR and en-US in parity.

Documents in `docs/` are Markdown, not HTML: GitHub renders them, they diff
line by line in review, and nobody has to generate a PDF to read one.

## Layout

```
cmd/agentd/       Single binary: serve | worker | migrate | verify
internal/
  domain/         Core types. No I/O, stdlib only
  ledger/         Append-only hash-chained run ledger
  gate/           The seven checks, four verdicts, approval release
  engine/         Loop interpreter: fold the ledger, decide the next action
  spec/           Versioned agent specifications
  tools/          MCP clients, effect classification
  model/          LLM providers
  trigger/        Cron, webhook, event
  httpapi/        HTTP + SSE
  auth/           OIDC, SAML, delegation
  web/            go:embed of the frontend build
migrations/       Numbered SQL: NNNN_description.sql
web/              React 19 + Vite + shadcn/ui
deploy/helm/      Installation chart
docs/             PRD, ADRs, technical notes
```

---

## Non-negotiable rules

### 1. TDD — the test comes first

Every new behaviour has a test written **before** the implementation. The test
fails first, then passes. If you cannot write the test, you do not yet
understand the requirement.

### 2. The ledger is immutable

There is no `UPDATE` and no `DELETE` on `run_steps` — the database enforces it
with a trigger. Code that tries to amend a recorded step is a bug, never an
optimisation. Corrections are new steps.

### 3. One writer per run (NF-15)

A run has one owner. Serialised writes, monotonic sequence. Never append steps
for the same run from two goroutines.

### 4. No effect bypasses the Gate

No tool call happens outside `gate.Evaluate`. There is no "just this once".

### 5. No secrets in the repository

No `.env`, no tokens, no credentials. Environment variables and the vault.

---

## Size limits

| Unit | Limit | On breach |
|---|---|---|
| Go file | 300 lines | Split by responsibility, never by "type" |
| Function | 40 lines | Extract a pure function |
| Cyclomatic complexity | 10 | Decision table or polymorphism |
| Function parameters | 4 | Options struct |
| Nesting depth | 3 | Guard clauses and early returns |
| React component | 150 lines | Extract a subcomponent |
| Hook | 80 lines | Split into composed hooks |
| Component props | 5 | Composition or a config object |
| Test file | no limit | Tests are documentation |

At ~250 lines in a Go file, **stop and refactor before continuing**.

---

## Go

### Principles

- **`internal/domain` does no I/O and knows no infrastructure.** If a type there
  needs a driver, an HTTP client or an ORM, it is in the wrong package. A pure
  library is allowed where the stdlib genuinely lacks the answer — today that is
  `golang.org/x/text/unicode/norm`, because Unicode normalisation is a table the
  stdlib does not ship and memory identity is wrong without it. Reach for this
  rarely, and say in the code why the stdlib was not enough.
- **Dependencies point inward:** `httpapi` → `engine` → `ledger` → `domain`.
  Never the reverse.
- **Interfaces are declared by the consumer, not the implementer.** The
  `Ledger` interface lives next to the `engine` that uses it, not next to the
  Postgres implementation. Go interfaces are structural — the implementation
  never imports the consumer.
- **Accept interfaces, return structs.**
- **`context.Context` is the first parameter** of every function that does I/O.
  Never store a `Context` in a struct.
- **Errors are values.** Wrap with `fmt.Errorf("...: %w", err)`. Sentinels via
  `errors.Is`, typed errors via `errors.As`.
- **Useful zero value.** A freshly declared struct is either usable or fails
  loudly.

### Forbidden

| Forbidden | Use instead |
|---|---|
| `panic` outside `init` or a truly impossible invariant | Return an `error` |
| `any` without a stated reason | Generics or a concrete type |
| Mutable package-level state | Injection through a struct |
| `time.Now()` inside business logic | An injectable `Clock` — otherwise tests are not deterministic |
| `math/rand` on an auditable path | Generate the ID at the edge and record it |
| ORM with automigrate | Explicit SQL in `migrations/` |
| `select` without `case <-ctx.Done()` | Always handle cancellation |
| A goroutine with no owner | Every goroutine has something that stops it |
| Logging tool arguments verbatim | They may carry personal data — log a reference |
| Float for money | Integer micros (`domain.Cost`) |

### Naming

| Item | Convention | Example |
|---|---|---|
| Package | Singular noun, lowercase | `ledger`, `gate` |
| Interface | Noun or `-er` | `Ledger`, `Appender` |
| Constructor | `New<Type>` | `NewMemory` |
| Sentinel error | `Err<Condition>` | `ErrSeqConflict` |
| Test | `Test<Unit>_<condition>_<expectation>` | `TestAppend_sameIdempotencyKeyTwice_secondRejected` |

---

## Tests

- **Test observable behaviour.** Never test a getter; never test that the
  language works.
- **One test, one conceptual assertion.** Several `assert`s about the same
  behaviour are fine; about different behaviours, split them.
- **Table-driven** for variations of one behaviour.
- **`t.Parallel()`** in every test that shares no state.
- **Never mock what you do not own.** For Postgres use a real container or the
  in-memory implementation — never a mock of the driver.
- **The fake enforces the same invariants as the real thing.** A test that
  passes against `ledger.Memory` must not fail in production because the fake
  was more permissive.
- **The name states the scenario.** `TestAppend_seqRewinds_rejected`, not
  `TestAppend2`.
- **Property tests** where they fit: the hash chain and the state fold are the
  natural candidates.

### Not a test

```go
// FORBIDDEN — asserts that Go works
func TestNewRun(t *testing.T) {
    r := NewRun()
    if r == nil { t.Fatal("nil") }
}
```

### A test

```go
// GOOD — asserts a domain invariant
func TestAppend_concurrentWriters_produceContiguousChainWithNoGaps(t *testing.T)
```

---

## Frontend

Frontend rules live in **[web/CLAUDE.md](web/CLAUDE.md)** and are binding for
everything under `web/`. Do not duplicate them here.

---

## Commits

- One commit, one logical change. Never squash the whole task into one.
- Format: `type(scope): description` — `feat(ledger): seal steps into a hash chain`
- Types: `feat`, `fix`, `refactor`, `test`, `docs`, `chore`, `perf`
- More than five files touched is probably two commits.

## Change process

This section is repository-wide: it applies under `web/` too. The reasoning
is in [NT-025](docs/NT-025-process-proportional-to-risk.md).

**Pick the tier before writing code**, check it before each push, and record
it with its reason in the pull request and as a `tier:A`, `tier:B` or
`tier:C` label. The highest applicable tier wins. When in doubt, use the
higher one. The reviewer may raise a tier and never lowers it. For a bot pull
request, the maintainer taking it on assigns the tier.

B and C can be pushed without prior review. Review B on the pull request.

| Tier | When | Process |
|---|---|---|
| **A — guarantees** | The change could affect a guarantee: the Gate, approvals and mandates; the ledger, the fold and run ownership; migrations; authentication, permissions and reach; credentials; effects on outside systems and their classification; compatibility across versions; what a person authorises in the console; disclosure, retention and erasure of data, logs and exports; the controls that protect these, such as required checks, review rules, release permissions, signing and deployment | Design note reviewed before code. TDD, a sabotage pass on each new guard, contention tests where there is concurrency, a rollout plan. The reviewer approves each head before it is pushed |
| **B — behaviour** | Behaviour that leaves every guarantee intact: a display filter, the manual, translations, a read-only field that exposes no new data. Runtime dependency updates start here | No design note. Use TDD for new behaviour. The pull request says who acts, where, what changes and what stays the same. Review it once in full. A defect blocks merge until the reviewer checks the fix and, for a behaviour change, its regression test. Review new scope separately. Other findings become follow-ups |
| **C — maintenance** | Unchanged behaviour and unchanged protections: typos, development tooling, refactors, stabilising a test without weakening it | Review optional. The author states why it qualifies; whoever approves the merge checks that reason and CI |

The list in Tier A gives examples; the guarantee decides, not the package. A
new capability's note first says who acts, on how many things and how often;
if that is unknown, the first delivery is small, still under Tier A.

**If the risk rises during the work**, stop, raise the tier and meet its
requirements before going on. Review the design of any Tier A work before
building it. If already written, flag the gap and agree with the reviewer
on how to rework it before any further push or merge.

**Every tier** needs green CI for the final head against the current `main`
before merge; recheck an old branch against the current base. Merging,
cutting a release, bumping the platform and deploying each still need their
own explicit approval.

## Definition of done

- [ ] Test written before the implementation, and it failed before it passed
- [ ] `make check` clean — build, vet, lint, test, race
- [ ] No Go file over 300 lines
- [ ] No `any` without a justifying comment
- [ ] `context.Context` threaded through every I/O path
- [ ] Errors wrapped with `%w`, not `%v`
- [ ] No personal data in logs
