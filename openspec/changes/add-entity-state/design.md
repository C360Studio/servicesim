# Design: entity state

## Context

- Job state is the only cross-request state that decides a response: `internal/jobs/jobs.go:1`. It is keyed by
  namespace and id, refuses at its bound (`DefaultMaxJobs = 256`, `:55`) and never evicts.
- `MintJob` writes only when `commits` holds: the client gets the body, or the attempt is `accepted`
  (`provider/jobs.go:207`). Faults apply after the handler returns (`provider/handle.go:296`), so the write has to
  predict the outcome.
- An `accepted` attempt on a request that wrote nothing is an error, tracked by `Exchange.recordable`
  (`provider/handle.go:384`, set at `provider/jobs.go:281` and `provider/cancel.go:209`).
- Each lane already carries namespace and scenario (`provider/lane.go:382`). One process can serve many scenarios from
  one job registry (`internal/server/server.go:397`), which is the cause of #21.
- Envelope keys are the `case` arms of `decodeProviderEntry` (`scenario/model.go:754`). Any other key is projection
  body. A scenario already has a top-level `seed:` for identifier derivation (`scenario/model.go:36`).
- Opt-ins such as `Cancellable` are `[]string` fields, and `ValidateScenario` rejects the block on any other entry
  (`provider/profile.go:177`, `provider/validate.go:140`).
- Reset drops the journal, faults and jobs together (`internal/admin/handler.go:363`, `testkit/server.go:837`).
- Provenance records describe goldens only (`contracts/contracts.go:37`). `provenance.yaml` is decoded leniently
  (`contracts/contracts.go:259`), so a new optional key does not break older bundles or older builds.

## Goals / Non-Goals

Goals: read-after-write through a profile's own Go; the same seed and request sequence give the same bytes; isolation,
bounds and reset match jobs. Non-goals are in the proposal.

## Decisions

### D1. Access is a transaction on the Exchange (recommended)

```go
func (x *Exchange) Records(fn func(*Records) error) error

func (r *Records) Get(collection, id string) (json.RawMessage, bool)
func (r *Records) List(collection string) []Record // insertion order
func (r *Records) Put(collection, id string, value json.RawMessage)
func (r *Records) Delete(collection, id string) bool
func (r *Records) NextID(prefix string) string // prefix + decimal counter, skipping live ids
```

`fn` works on a staged view that sees its own writes. Staged writes and counter moves are kept only if `fn` returns nil,
the request carries no error finding, the bound holds, and `commits(x.Fault())` is true. Transactions on one namespace
are serialised. An update keeps a record's list position. Values are copied in and out.

- A dropped write still returns nil, so the handler renders normally and the fault replaces the response. This is what
  `MintJob` does. A read-only transaction claims no fault attempt.
- `fn`'s own error comes back unchanged, so an unknown section becomes the vendor's 400 with nothing written.
- **Alternative: separate `Put`/`Get` calls**, each applying the predicate. Less API, but a write touching two records
  can half-apply, and concurrent read-modify-write races.
- **Alternative: commit in `Handle` after the handler returns.** No prediction needed, but the lock must span the whole
  handler, and a handler could not see that it had hit the bound.
- **Adopter seam:** validate the request before calling `Records`, call it at most once per request for writes, and never
  nest it (a nested call returns an error). A handler that ignores the error serves success for a refused write, but the
  finding is still journaled.

### D2. Scope is namespace, scenario and entry (recommended)

The seed belongs to a scenario. With jobs' namespace-and-entry key, whichever scenario was called first would seed the
records for all of them, so the answer would depend on call order. **Alternative: match jobs today**; consistent, but it
builds #21 into a second store. Seam: none for single-scenario processes, which is how tests normally run.

### D3. The seed is a tenth envelope key, `state:` (recommended)

`ProviderEntry.State` holds the undecoded node. No schema version bump: optional keys are the compatible extension
(`scenario/load.go:95`). **Alternative: inside the projection body**; no envelope change, but the body belongs to a turn,
so a multi-turn entry has no single place for it. Seam: an out-of-tree profile with its own body key named `state` must
rename it. No profile in this repository has one.

### D4. Opt-in and seeding are one field (recommended)

```go
Stateful map[string]func(e *scenario.ProviderEntry, r *Records) error
```

Keys are entry kinds, checked by `NewSet`. The function fills an empty store. It runs at load against a scratch store,
so a bad seed is a load finding, and again on the first use after start or reset. **Alternative: `[]string` like
`Cancellable`, plus a separate seed hook**; matches the existing style, but allows one without the other. Seam: a nil
function means the entry starts empty and a `state:` block on it is a load error.

### D5. Bound and failure (recommended)

`--max-records` / `SERVICESIM_MAX_RECORDS`, default 1,024 per namespace across its entries. Over the bound, `Records`
returns `ErrRecordLimit` and journals `state.limit_reached`; the handler renders its vendor's error. A stateful profile
served with no store fails with `state.unavailable`, because a silent empty store would look like a client bug. Hand-built
`Deps` get a store from `testkit.NewRecords()`. **Alternative: reuse `--max-jobs`**; one flag fewer, but one number would
bound two unrelated things.

### D6. No visibility outside the vendor's routes (recommended)

House rule 4 requires redaction before retention. Records hold client-sent values that must be read back exactly, so they
cannot be redacted. They are therefore never journaled, logged, listed or quoted in a finding. **Alternative: a read-only
admin listing**; easier debugging, but a new path for a credential to leak. Seam: to inspect state, call the vendor's GET.

### D7. Behavioural provenance (recommended)

`provenance.yaml` gains an optional `behaviours:` list: `rule`, `documentation_url`, `verified`, `kind`, `note`.
`contracts.Conform` checks each entry is complete; `testkit.ValidateProfile` fails a stateful profile with none. The guide
asks for one sequence test per rule. **Alternative: sequence goldens**; stronger, since the bytes are pinned, but it needs
a new file format and runner before one stateful profile exists. ADR 0002 gains a dated amendment.

## Risks / Trade-offs

- The bound counts records, not bytes. One value can be as large as a request body (1 MiB by default).
- Nothing checks that a listed behaviour has a test, or that the code does what the page says. Review owns that.
- Concurrent creates in one namespace get ids in arrival order, as call indexes do today.
- New exported surface is permanent. In `provider`: `Records`, `Record`, `Exchange.Records`, `Profile.Stateful`,
  `ErrRecordLimit`, two `Deps` fields (store, bound) and the finding codes. Elsewhere: `ProviderEntry.State`, a behaviour
  record and its reader in `contracts`, and `testkit.NewRecords` with its store type.

## Migration Plan

Additive. Existing scenarios and profiles are untouched. Ships in the next minor release.

## Open Questions

None beyond the decisions above, each of which carries a recommended answer. They cover the five questions in #40.
