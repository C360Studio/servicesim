# Proposal: entity state a profile can read back

Track: design. Issue: #40.

Approved-by: Coby (2027-01-01) sha256:ddd4a38bcbb3

## Decisions you are making by approving

Approving accepts the recommended option of each decision unless you name another.

- **Writes inside a profile's own code.** A profile changes its records in one all-or-nothing step. If the step fails,
  or the scenario scripts a fault that loses the request, nothing changes. Scenario files gain no resource language.
- **State belongs to one namespace, one scenario and one entry.** Two scenarios served by one process never share
  records, because each starts from its own seed. Async jobs keep their looser scope until #21 is decided.
- **Starting records go in a new `state:` block.** It sits beside `turns:` in the scenario. Existing files load
  unchanged and the schema version does not move, but a file that uses the block fails to load on older releases.
- **A profile must opt in.** A `state:` block on any entry that does not support it is a load error, and a broken
  starting state is reported at startup rather than on the first request.
- **A full namespace refuses the write.** Nothing is evicted. The default limit is 1,024 records per namespace, and a
  new flag changes it.
- **Records are not shown anywhere except the vendor's own routes.** They hold what clients sent, which cannot be
  masked without breaking the read-back. So there is no admin listing and no test helper that dumps them.
- **Each behaviour needs a documentation source.** A stateful profile must list every behavioural rule it implements,
  with the vendor page and the date it was checked. The conformance suite fails a stateful profile that lists none.

## Why

Responses are chosen from a script, so nothing a request writes changes what a later request reads. A client that sends
the wrong write still reads back the scripted right answer. A profile can keep its own map today, but that map would
escape namespace isolation, limits and reset.

The adopter is `gh-asana-sync`, whose convergence test runs a sync twice and expects no writes the second time
(C360Studio/gh-asana-sync#15 is blocked on this).

## What Changes

- New: a bounded in-memory record store, reached from a request and dropped by the existing reset.
- New: `state:` in the scenario, the profile opt-in, and the limit flag.
- New: behavioural provenance in contract bundles, checked by conformance.
- New: a small stateful resource in `examples/profile`, proving the seam from outside this module.

## Non-goals

- Resources, relations or routes declared in YAML.
- An Asana profile in this repository.
- Any admin endpoint that lists or changes records.
- Query-string matchers. A list handler does its own paging.
- Changing how jobs are scoped (#21), or the empty-path-id redirect (#24).
