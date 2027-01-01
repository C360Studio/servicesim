# Servicesim rule index

What enforces each rule in `AGENTS.md`. The numbered sections have the same titles and the same number of rows, in the
same order; `task ateam:doctor` checks titles and counts. "Gaps" names what only review catches.

## 1. The verified contract wins, always

| Rule | Enforced by | Gaps |
| --- | --- | --- |
| A wire field comes from `profiles/<provider>/contracts/`, never from memory | `TestConformance` in each profile (`testkit.ValidateProfile`, `contracts.Conform`) checks provenance and golden coverage | Whether the contract file still matches the vendor is review only |

## 2. Determinism is the product

| Rule | Enforced by | Gaps |
| --- | --- | --- |
| No wall clock, randomness, UUID or map order on a response path | Byte-identity tests, such as `TestDeterminismByteIdentical` and `TestRenderMapKeyOrderIsStableAcrossRuns` | No check bans the calls themselves; a new response path needs its own test |

## 3. Fail closed, never proxy

| Rule | Enforced by | Gaps |
| --- | --- | --- |
| No real vendor hostname in scenarios, fixtures or Go source without the allow marker | `task lint:hosts` | Knows only the hosts in its base pattern and those `--print-hosts` prints |
| An unmatched method, path, provider or scenario gets a provider-shaped error | `TestHandler_FailsClosed` (admin listener); provider handler tests | That no code dials outward is review only |

## 4. Credentials never survive a round trip

| Rule | Enforced by | Gaps |
| --- | --- | --- |
| Redact before retention: journal, logs, errors, query strings and URL userinfo; no flag disables it | `TestCredentialsNeverSurviveARoundTrip`, `TestHandler_RequestsNeverServesACredential`, `TestHandleLoggerNeverSeesRawCredential` | A new retained field needs its own test; known gap: #33 |

## 5. Strict about requests, tolerant about responses

| Rule | Enforced by | Gaps |
| --- | --- | --- |
| Every request property the vendor documents as required or typed is validated | Each profile's handler tests | Completeness against the contract is review only |

## 6. Process isolation over shared mutable state

| Rule | Enforced by | Gaps |
| --- | --- | --- |
| No admin endpoint mutates scenario state; `provider.Profile` has no admin-route field | Structural: a profile has nowhere to declare an admin route | A change to `internal/admin` itself is review only |

## 7. Consumers pay for every exported symbol

| Rule | Enforced by | Gaps |
| --- | --- | --- |
| The exported surface is the six seam packages plus what a profile must name; the rest is `internal/` | `TestExamplesUseOnlyTheirModulesPublicSurface` and `profiles/no_privilege_test.go` prove the seam suffices | Whether a new export is needed is review only |

## 8. Agent workflow

| Rule | Enforced by | Gaps |
| --- | --- | --- |
| Clarify, Claim, Merge and Close as below; non-trivial work stops at proposal approval | `ateam state spec-check` (approval digest, holds); review | Clarify and Claim are review only |
| A pull request reaches `main` only by squash merge, up to date, with CI green and, when it changes code, an independent review record | The `main-required-checks` ruleset; `.github/workflows/merge-check.yml` (`ateam review gate`) | The workflow file comes from the pull request, so a change that weakens it is caught by review only |
| `task verify` passes before a pull request is marked ready | `task verify`; CI runs the same steps | None |
| A new or changed Go test cites an OpenSpec requirement (`// spec: <capability> / <title>`) | `task test:spec`; CI on pull requests | Untouched older tests are exempt; whether the test proves the requirement is review only |
| Non-trivial logic ships with a test shown able to fail; undo a mutant with `ateam mutate` or a checksummed copy, never `git checkout`, `restore`, `stash`, `clean` or `reset --hard` | `scripts/ateam mutate`; review | Review only that it was run |
| `CLAUDE.md` only imports this file, which stays under 24,000 bytes and mirrors `.agents/rules-index.md` | `task ateam:doctor`; CI | Row meaning is review only |
