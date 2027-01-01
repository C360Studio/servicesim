package provider

import (
	"encoding/json"
	"errors"

	"github.com/c360studio/servicesim/internal/records"
	"github.com/c360studio/servicesim/scenario"
)

// Finding codes entity state raises while serving a request.
const (
	// CodeStateLimitReached is raised when a write, or an entry's starting
	// state, would take its namespace past the record bound. Nothing is written
	// and nothing is evicted.
	CodeStateLimitReached = "state.limit_reached"

	// CodeStateUnavailable is raised when [Exchange.Records] cannot run at all:
	// the entry is not in its profile's [Profile.Stateful], Deps.Records is nil,
	// the namespace was refused, or the starting state failed to load. Each is a
	// setup mistake rather than something the vendor would say.
	CodeStateUnavailable = "state.unavailable"
)

// ErrRecordLimit is what [Exchange.Records] returns when the namespace is at
// its bound. The finding is already recorded; the handler renders whatever its
// vendor answers when it cannot store any more.
var ErrRecordLimit = records.ErrLimit

var (
	errRecordsUnavailable = errors.New("provider: entity state is unavailable to this request")
	errRecordsNested      = errors.New("provider: Records called inside a Records transaction")
)

// Record is one stored value and the identifier it was stored under.
type Record struct {
	ID    string
	Value json.RawMessage
}

// Records is one transaction over an entry's entity state. Its methods see the
// transaction's own writes. It is valid only until the function it was passed
// to returns; using it later panics.
//
// Collections are names the profile chooses, and exist as soon as something is
// put in them. Values are the profile's own JSON and are copied in and out.
// The framework never reads a value, and never shows one in the journal, a log,
// a finding or an admin response: a stored value is what a client sent, and
// masking it would break the read-back.
type Records struct{ tx *records.Tx }

// Get returns the value stored under id, and whether there is one.
func (r *Records) Get(collection, id string) (json.RawMessage, bool) { return r.tx.Get(collection, id) }

// List returns every record in a collection, in insertion order. It is never
// nil.
func (r *Records) List(collection string) []Record {
	stored := r.tx.List(collection)
	out := make([]Record, len(stored))
	for i, rec := range stored {
		out[i] = Record(rec)
	}
	return out
}

// Put stores value under id. A new record goes last in its collection;
// replacing one keeps its place.
func (r *Records) Put(collection, id string, value json.RawMessage) { r.tx.Put(collection, id, value) }

// Delete removes a record and reports whether it was there.
func (r *Records) Delete(collection, id string) bool { return r.tx.Delete(collection, id) }

// NextID mints an identifier: prefix followed by a decimal counter that starts
// at 1. An empty prefix gives an all-digit identifier. One that a record in any
// collection has, or had before it was deleted, is skipped. The counter is part of the state, so a dropped write spends nothing
// and two namespaces mint the same sequence.
func (r *Records) NextID(prefix string) string { return r.tx.NextID(prefix) }

// Records runs fn as one transaction over the entity state of this request's
// namespace, scenario and entry. Transactions in one namespace run one at a
// time.
//
// fn's writes are kept all together or not at all. They are kept when fn
// returns nil, the request has no error finding, the namespace stays within its
// bound, and this request's fault attempt delivers the response body or is
// marked accepted — the rule [MintJob] follows. A write dropped because of a
// fault or a finding is not an error: the handler renders normally, and the
// fault or its own rejection replaces the response.
//
// It returns fn's error unchanged, so a handler can tell a reference to an
// unknown record from success; [ErrRecordLimit] at the bound; or another error,
// with a [CodeStateUnavailable] finding, when there is no state to use. On any
// error nothing was written.
//
// A transaction that writes claims this request's fault attempt, as MintJob
// does; one that only reads, or whose fn fails, claims none. So validate the
// request before calling it, write in one transaction per request, and do not
// refuse the request after a write was kept. The response must not stream and
// must stay fault-eligible, for the reasons MintJob gives. Calling Records from
// inside fn is an error.
func (x *Exchange) Records(fn func(*Records) error) error {
	if x.inRecords {
		return errRecordsNested
	}
	seed, ok := x.stateful[x.entryKind()]
	switch {
	case !ok:
		x.Fail(CodeStateUnavailable, "",
			"entry %q keeps no entity state; its profile must name the entry kind in Stateful", x.entryName())
		return errRecordsUnavailable
	case x.Deps.Records == nil:
		x.Fail(CodeStateUnavailable, "",
			"this process was composed without a record store; set Deps.Records (testkit.NewRecords in a test)")
		return errRecordsUnavailable
	case x.HasFinding(CodeNamespaceLimit):
		// The finding already says why. Running would create state for a
		// namespace the process refused to admit.
		return errRecordsUnavailable
	}

	x.inRecords = true
	defer func() { x.inRecords = false }()

	entry := x.Entry()
	var seedErr error
	var seedTx func(*records.Tx) error
	if seed != nil && entry != nil && entry.State != nil {
		run := seedFunc(seed, entry)
		seedTx = func(tx *records.Tx) error {
			seedErr = run(tx)
			return seedErr
		}
	}

	lane := x.Lane()
	err := x.Deps.Records.Do(
		records.Scope{Namespace: lane.Namespace, Scenario: x.Deps.Scenario, Entry: x.entryName()},
		seedTx,
		func(tx *records.Tx) error { return fn(&Records{tx}) },
		func() bool {
			if x.Failed() {
				return false
			}
			x.recordable = true
			return commits(x.Fault())
		})
	switch {
	case seedErr != nil:
		// Load ran the same function over the same block, so this is a seed that
		// depends on something else, or a scenario nobody validated. The error is
		// not quoted: it is a profile's own text and may carry a seeded value.
		x.Fail(CodeStateUnavailable, "", "the starting state of entry %q was refused; loading the scenario reports why", x.entryName())
		return errRecordsUnavailable
	case errors.Is(err, records.ErrLimit):
		x.Fail(CodeStateLimitReached, "",
			"namespace %q would hold more than its maximum of %d records; reset it with POST /__admin/reset, "+
				"give each test its own namespace, or raise --max-records",
			lane.Namespace, x.Deps.Records.Bound())
		return ErrRecordLimit
	}
	return err
}

// entryKind is the entry kind this request is served as: the profile's own kind
// when the entry is addressed by the listener's name, which differs from it on
// an instanced listener, and the entry's name otherwise.
func (x *Exchange) entryKind() string {
	name := x.entryName()
	if name == string(x.Provider) && x.kind != "" {
		return x.kind
	}
	return name
}

// seedFunc adapts a profile's seed function to the store.
func seedFunc(
	seed func(*scenario.ProviderEntry, *Records) error, e *scenario.ProviderEntry,
) func(*records.Tx) error {
	return func(tx *records.Tx) error { return seed(e, &Records{tx}) }
}
