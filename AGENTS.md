# Servicesim Project Context

A deterministic service-simulator framework: one binary, one image, one listener per provider profile. It ships
four profiles today — Exa, Tavily, Perplexity and MCP — so that consuming repositories can test their research
and tool adapters fast, offline, and without spending money on paid APIs.

## Tech Stack

- Go 1.26, standard library first
- `net/http` with Go 1.22+ `ServeMux` pattern routing (`"POST /search"`) — no router dependency
- `log/slog` for structured, credential-free logs
- Task (task runner) — run `task --list` for all commands
- revive for lint, pinned through go.mod's `tool` directive

### Dependency budget

The entire non-test dependency set is `gopkg.in/yaml.v3`. Tests may additionally use
`github.com/stretchr/testify` and `github.com/google/go-cmp`.

Adding a dependency needs a reason that survives this question: *Servicesim is imported by other repositories'
test suites — is this dependency worth putting in their build graph?* Usually the answer is no. There is no chi,
gin, viper, zap, cobra or mock framework here, and that is deliberate.

## Architecture

```text
scenario YAML ──► canonical sources ──► per-provider projection ──► wire response
                                             │
                                             ├─► exa      listener :8081  POST /search …
                                             ├─► tavily   listener :8082  POST /search …
                                             ├─► perplexity listener :8083  POST /v1/sonar, POST /v1/agent …
                                             └─► mcp      listener :8084  POST /mcp

     admin listener :8080  /healthz  /readyz  /__admin/requests  /__admin/namespaces  /__admin/scenario
                            /__admin/jobs  /__admin/reset
```

A listener line names a route or two, and `…` marks that it serves more: other operations, and the poll, HEAD, retrieve
and cancel routes of the async surfaces. `go run ./cmd/servicesim --print-routes` lists every provider route; the
diagram is orientation, not the route table.

Separate listeners are not a stylistic choice — Exa and Tavily both serve `POST /search`, so preserving each
vendor's real path requires one listener per provider. The four listeners above are reference profiles under
`profiles/<name>`, composed by the root `servicesim` package (`Main`/`Run`) from a `provider.Set` —
`cmd/servicesim/main.go` registers `profiles.Reference()`, and a consumer's own binary registers its own profiles
the same way (`docs/adr/0003-framework-seam.md`). The built-in scenario corpus (`scenarios/`) is reference-only:
it scripts only these four profiles, and a profile registered elsewhere ships its own scenario files rather than
relying on an overlay.

The design of record is `docs/design/package-design.md`. The requirements it implements are
`docs/architecture-and-implementation-plan.md`.

## The house rules

### 1. The verified contract wins, always

`profiles/<provider>/contracts/README.md` records what the vendor's live documentation actually says, with the
URLs it was read from and the date (the repository-root `contracts/` package README is the index across the four
bundles and the shared discipline). When any other document in this repository disagrees with it — including the
plan — the contract file is right and the other document is stale. The plan document was written from a snapshot and has
already been wrong about Exa's `score` field, Tavily's `response_time` type, and Perplexity's `usage` shape.

Never write a wire field from memory. Read the contract file.

| Gate | Rule | Where |
| --- | --- | --- |
| `test+review` | A wire field comes from `profiles/<provider>/contracts/`, never from memory | `contracts/README.md` |

### 2. Determinism is the product

The same scenario and the same request must produce byte-identical responses, identifiers and ordering. That
means: no `time.Now()` on a response path, no `math/rand`, no `crypto/rand`, no UUIDs, no map iteration order
leaking into output. IDs derive from stable fixture keys. Time comes from an injectable clock.

A flaky simulator is worse than no simulator, because it makes every consumer's test suite flaky and they will
blame their own code first.

| Gate | Rule | Where |
| --- | --- | --- |
| `test+review` | No wall clock, randomness, UUID or map order on a response path | `docs/design/package-design.md` |

### 3. Fail closed, never proxy

An unmatched method, path, provider or scenario returns a provider-shaped error. Servicesim never dials outward.
The `scripts/lint-no-live-hosts.sh` guard exists because the failure mode it prevents — a base URL quietly
resolving to a real paid API — is silent, expensive, and discovered in a billing statement.

Scenario and fixture data may only use reserved domains (`.test`, `.example`, `.invalid`, `example.com`).

| Gate | Rule | Where |
| --- | --- | --- |
| `lint` | No real vendor hostname in scenarios, fixtures or Go source without the allow marker | `scripts/lint-no-live-hosts.sh` |
| `test+review` | An unmatched method, path, provider or scenario gets a provider-shaped error | `docs/design/package-design.md` |

### 4. Credentials never survive a round trip

Redaction happens before anything is retained, not on the way out. `Authorization`, `x-api-key`, and JSON
properties whose names indicate credentials are redacted in the journal, in structured logs, and in error
messages. There is no configuration flag that turns this off.

The test that matters is not "does redaction work" but "can a credential reach a retained structure by *any*
path" — headers, body, query string, URL userinfo, or an error that wraps the raw request.

| Gate | Rule | Where |
| --- | --- | --- |
| `test+review` | Redact before retention: journal, logs, errors, query strings and URL userinfo; no flag disables it | `internal/redact` |

### 5. Strict about requests, tolerant about responses

Validate the request hard: method, route, content type, auth placement, required fields, field types, enum
values. A consumer must be able to prove it sent the *correct vendor request*, not merely that it got a response.

Consumers, by contrast, must tolerate unknown response fields, because real APIs evolve additively. The
`extra-fields` scenario exists to prove they do.

| Gate | Rule | Where |
| --- | --- | --- |
| `test+review` | Every request property the vendor documents as required or typed is validated | `profiles/<provider>/contracts/README.md` |

### 6. Process isolation over shared mutable state

Parallel test suites start separate processes or containers. `POST /__admin/reset` is a local-development
convenience, not a concurrency mechanism. Do not add admin endpoints that mutate scenario state — a mutable
admin API becomes hidden shared state between concurrent tests, and the resulting flakes are miserable to debug.
The admin surface is framework-owned and closed to composition: `provider.Profile` has no admin-route field and
the composition root accepts none, so this is structural, not a review gate (D-3, `docs/adr/0003-framework-seam.md`).

| Gate | Rule | Where |
| --- | --- | --- |
| `review` | No admin endpoint mutates scenario state; `provider.Profile` has no admin-route field | `docs/adr/0003-framework-seam.md` |

### 7. Consumers pay for every exported symbol

Other repositories import six packages and pin a released version: `provider`, `scenario`, `testkit`, `contracts`,
`scenarios` (the built-in corpus, reference-only) and the root `servicesim` composition package. Anything exported
is a compatibility obligation. Keep the exported surface small; put everything else in `internal/`. Those six are
the seam; `profiles/<name>` are reference examples, importable so a consumer can compose ours alongside their own,
whose exported surface is trimmed to what a consumer actually needs to name
(`docs/adr/0003-framework-seam.md`).

| Gate | Rule | Where |
| --- | --- | --- |
| `test+review` | The exported surface is the six seam packages plus what a profile must name; the rest is `internal/` | `docs/adr/0003-framework-seam.md` |

### 8. Agent workflow

[ateam](https://github.com/C360Studio/ateam) supplies the shared protocol, skills, role contracts and hooks under
`.agents/`. `scripts/ateam` runs the release pinned in `.agents/ateam.json`; install it with `task tools:ateam`.

| Gate | Rule | Where |
| --- | --- | --- |
| `review` | Clarify, Claim, Merge and Close as below; non-trivial work stops at proposal approval | `.agents/protocol.md` § 2 |
| `merge:check` | A pull request reaches `main` only by squash merge, up to date, with CI green and, when it changes code, an independent review record | `.agents/contracts/reviewer.md`, *Record* |
| `verify` | `task verify` passes before a pull request is marked ready | `Taskfile.yml` |
| `verify` | A new or changed Go test cites an OpenSpec requirement (`// spec: <capability> / <title>`) | `.agents/protocol.md`, *Test-to-spec attribution* |
| `verify+review` | Non-trivial logic ships with a test shown able to fail; undo a mutant with `ateam mutate` or a checksummed copy, never `git checkout`, `restore`, `stash`, `clean` or `reset --hard` | `.agents/protocol.md` § 3 |
| `verify` | `CLAUDE.md` only imports this file, which stays under 24,000 bytes and mirrors `.agents/rules-index.md` | `.agents/README.md` |

## Ponytail decision ladder

The best code is the code never written. Before adding code, stop at the first step that answers the need:

1. **Does it need to exist?** Name the caller or requirement that needs it today. This cuts mechanism, not capability:
   dropping an input users already have is the owner's decision.
2. **Already in this codebase?** Reuse it.
3. **Standard library?** Prefer it.
4. **Installed dependency?** Use it; see the dependency budget before adding one.
5. **Readable at a glance?** Prefer flat, obvious code.
6. **Minimum complete change.** Finish every caller, test and fixture it touches. Mark a deliberate limit with
   `// shortcut: <the limit>, <when to upgrade>`.

Never cut: validation at trust boundaries, error handling that prevents data loss, context propagation, security, or
tests on non-trivial logic. End a task or handoff with one or two lines on what you skipped and the remaining risk.

## Four workflow gates

The full protocol is [`.agents/protocol.md`](.agents/protocol.md) § 2.

- **Clarify:** read the named issue, PR or file first, then confirm the deliverable, scope and non-goals, definition of
  done, and stop boundary. Non-trivial work declares a `quick` or `design` track and stops at proposal approval.
- **Claim:** a draft PR with `Closes #n`, from a worktree at `.worktrees/<agent>-<topic>` on an agent-prefixed branch
  (`claude/`, `codex/`, `gemini/`), with an OpenSpec change under `openspec/changes/<id>/` for non-trivial work.
- **Merge:** `task verify` green on a clean tree; `implemented-by:` and a not-weaker `reviewed-by:` recorded with model
  and effort, as [the reviewer contract](.agents/contracts/reviewer.md) says. `main` takes no direct pushes: the
  `CI Status Check` and `Merge check` checks are required, and `task merge:check -- <n>` runs the second locally.
- **Close:** archive the OpenSpec change after the approving review, merge, then remove the worktree and its branch.

## Commands

```bash
task check          # everything CI gates on: lint, race tests, build, image smoke test
task test           # go test -race -count=1 ./...
task lint           # vet, gofmt, revive, live-host guard, docs guard, markdownlint
task build          # bin/servicesim
task image:smoke    # build the image, assert non-root + healthy + all listeners answer
task verify         # task check plus the ateam harness checks (doctor, OpenSpec, test citations)
```

`task verify` is the pre-push gate. CI runs the same steps, so a green `task verify` should mean a green CI.

## Lint expectations

revive runs with `warningCode = 1`, so warnings fail the build. In practice that means every exported symbol
needs a doc comment, every package needs a package comment, initialisms are capitalised (`ID`, `URL`, `API`,
`JSON`, `HTTP`), unused parameters are named `_`, and nothing shadows a builtin (`max`, `min`, `cap`, `len`,
`new`).

## Testing

- Table-driven tests; test behaviour and outcomes, not implementation details.
- Explicit synchronisation over sleeps. A test that sleeps to wait for a goroutine is a future flake.
- Fault timing tests use the injectable clock, not real durations.
- Golden wire fixtures cover only the consumed contract and carry their documentation URL and verification date.

## What Servicesim is not

It does not reproduce ranking or semantic relevance, does not generate realistic answers from arbitrary input,
is not a proxy or gateway, does not store real credentials or unsanitised recorded traffic, and does not
implement every field of every vendor — for the four shipped profiles or for any profile added later. Requests to
make it "more realistic" in these directions are out of scope — the value here is determinism, not fidelity to a
vendor's ML behaviour. It is also not a generic mock server: a profile is a verified vendor contract plus
deterministic scenarios, added the way the shipped profiles were — which, out of tree, means
`testkit.ValidateProfile` and `contracts.Conform` in your own CI — not free-form request/response configuration.
