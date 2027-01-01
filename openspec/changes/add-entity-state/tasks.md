# Tasks

## 1. Approval

- [ ] 1.1 Owner approves the proposal and design. Hold: OPEN-Q proposal awaits owner approval

## 2. Store

- [ ] 2.1 Add `internal/records`: scope key, staged transaction, insertion order, counter, bound, `ResetIn`, `Reset`.
      Premise: `internal/jobs/jobs.go:460` is the reset shape. Accept: unit tests under `-race`, plus a history test
      against a plain reference model.

## 3. Scenario and profile seam

- [ ] 3.1 Decode `state:` into `ProviderEntry.State`. Premise: `scenario/model.go:754`. Accept: every built-in scenario
      loads unchanged, and the reserved-key agreement test covers the new key.
- [ ] 3.2 Add `Profile.Stateful`, its `NewSet` check, the load error on other entries, and the scratch seed run.
      Premise: `provider/validate.go:140`. Accept: a bad seed fails startup with the entry's YAML path.
- [ ] 3.3 Add `Exchange.Records` with the commit rule, and mark a writing request `recordable`.
      Premise: `provider/jobs.go:207`, `provider/handle.go:384`. Accept: a table over every fault kind shows state changes
      exactly when the body is delivered or the attempt is `accepted`.

## 4. Composition

- [ ] 4.1 Wire the store, `--max-records`, and both resets. Premise: `internal/server/server.go:397`,
      `internal/admin/handler.go:363`, `testkit/server.go:837`. Accept: resetting one namespace re-seeds it and leaves
      another untouched.
- [ ] 4.2 Prove a credential-shaped value in a record reaches no journal entry, log line or admin response.

## 5. Behavioural provenance

- [ ] 5.1 Add `behaviours:` to `contracts`, its `Conform` check, and the `ValidateProfile` check.
      Premise: `contracts/contracts.go:130`. Accept: a stateful profile with none fails, and a stateless one is unaffected.

## 6. Proof and documentation

- [ ] 6.1 Add a stateful resource to `examples/profile`: create, list, update, read back, with no turn scripting the
      result. Accept: two runs give identical bytes, and the module imports only the public surface.
- [ ] 6.2 Document it: `docs/building-a-profile.md`, `docs/scenario-schema.md`, `README.md` flags, ADR 0002 amendment.
- [ ] 6.3 `task verify` passes on a clean tree.

## 7. Close

- [ ] 7.1 After the approving review, archive this change in a documents-only commit.
