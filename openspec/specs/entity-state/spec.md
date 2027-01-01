# entity-state Specification

## Purpose

Lets a profile answer a request from what an earlier request wrote, inside the framework's own isolation, bounds, reset
and fault rules. The design and its decisions are in `openspec/changes/archive/2027-01-01-add-entity-state/`.

## Requirements

### Requirement: Read after write

A stateful profile SHALL be able to answer a request from records that an earlier request wrote, without a scenario turn
scripting the result.

#### Scenario: Create, update and read back

- **WHEN** a client creates a record, updates it, and then lists the collection
- **THEN** the list holds the record with its updated values

### Requirement: Deterministic records

The same seed and the same request sequence SHALL produce byte-identical responses and identifiers. Lists SHALL be in
insertion order, and an update SHALL NOT move a record.

#### Scenario: The sequence is repeated in a fresh namespace

- **WHEN** one request sequence runs in two namespaces
- **THEN** both receive identical bodies and identifiers

#### Scenario: A minted identifier meets a seeded one

- **WHEN** the next counter value is the identifier of a live record
- **THEN** that value is skipped and the seeded record is unchanged

### Requirement: Isolated records

Records SHALL be scoped to one namespace, one scenario and one provider entry. A reset SHALL drop the records in its
scope, and the next request there SHALL start from the seed.

#### Scenario: One namespace is reset

- **WHEN** two namespaces hold records and one is reset
- **THEN** the reset namespace answers from its seed and the other is unchanged

#### Scenario: Two scenarios share a namespace

- **WHEN** a record is created under one scenario
- **THEN** the same namespace under another scenario does not see it

### Requirement: Atomic writes under faults

A group of writes SHALL apply completely or not at all. A write SHALL apply only when the client will receive the
response body or the fault attempt is `accepted`.

#### Scenario: The write is faulted

- **WHEN** a create draws a fault that replaces its response
- **THEN** no record exists and no identifier is used up

#### Scenario: The write is accepted and the reply is lost

- **WHEN** a create draws an `accepted` attempt that closes the connection
- **THEN** the client receives no usable reply and a later list holds the record

#### Scenario: The handler refuses part way through

- **WHEN** a handler writes one record and then finds a reference to an unknown one
- **THEN** neither change is kept and the client receives the vendor's error

### Requirement: Bounded records

A namespace SHALL hold no more records than the configured bound. A write past it SHALL be refused with a finding and
SHALL evict nothing.

#### Scenario: The namespace is full

- **WHEN** a create would exceed the bound
- **THEN** the client receives a provider-shaped error, a finding is journaled, and existing records are unchanged

### Requirement: Declared starting state

A scenario entry SHALL be able to declare starting records in a `state:` block. The block SHALL be a load error on an
entry whose profile does not support it, and an invalid one SHALL fail at load.

#### Scenario: The entry has no state support

- **WHEN** a scenario declares `state:` on an entry that did not opt in
- **THEN** loading fails with a finding that names the entry

#### Scenario: The scenario has no state block

- **WHEN** an existing scenario is loaded
- **THEN** it loads and serves as it did before

### Requirement: Private records

Record contents SHALL NOT appear in the journal, logs, findings or any admin response.

#### Scenario: A credential is stored in a record

- **WHEN** a client writes a credential-shaped value into a record field
- **THEN** only the vendor's own routes return it

### Requirement: Sourced behaviour

A stateful profile's contract bundle SHALL list each behavioural rule with its documentation URL and verification date.

#### Scenario: A stateful profile lists no behaviours

- **WHEN** the conformance suite runs against it
- **THEN** the suite fails and says what is missing
