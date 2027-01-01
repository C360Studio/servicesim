package provider

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/c360studio/servicesim/internal/records"
	"github.com/c360studio/servicesim/scenario"
)

// seedNotes reads `state: {notes: {id: text}}`-shaped blocks, in file order.
func seedNotes(e *scenario.ProviderEntry, r *Records) error {
	var body struct {
		Notes []struct {
			ID   string `yaml:"id"`
			Text string `yaml:"text"`
		} `yaml:"notes"`
	}
	if err := scenario.DecodeStrict(e.State, &body); err != nil {
		return err
	}
	for _, n := range body.Notes {
		if n.ID == "" {
			return errors.New("a note needs an id")
		}
		r.Put("notes", n.ID, json.RawMessage(`"`+n.Text+`"`))
	}
	return nil
}

func statefulProfile(h Handler) Profile {
	p := acmeProfile(h)
	p.Stateful = map[string]func(*scenario.ProviderEntry, *Records) error{"acme": seedNotes}
	return p
}

const seededScenario = `
version: 1
name: seeded
providers:
  acme:
    state:
      notes:
        - {id: "1", text: one}
`

// seeded is one loaded scenario, as a process has it: every request shares the
// pointer, which is what scopes its records.
var seeded = sync.OnceValue(func() *scenario.Scenario {
	s, _, err := scenario.Parse([]byte(seededScenario))
	if err != nil {
		panic(err)
	}
	return s
})

// recordsExchange is an Exchange as Profile.Handler would install it, with the
// fault attempt already claimed.
func recordsExchange(t *testing.T, store *records.Store, attempt *scenario.FaultAttempt) *Exchange {
	t.Helper()
	x := &Exchange{
		Deps:     Deps{Scenario: seeded(), Records: store}.Normalized(),
		Provider: "acme",
		Route:    Route{Pattern: "POST /notes", FaultKey: "acme:notes"},
		kind:     "acme",
		stateful: statefulProfile(okHandler(`{}`)).Stateful,
		claimed:  true,
		decision: FaultDecision{Attempt: attempt},
	}
	return x
}

func noteIDs(t *testing.T, store *records.Store) []string {
	t.Helper()
	ids := []string{}
	x := recordsExchange(t, store, nil)
	require.NoError(t, x.Records(func(r *Records) error {
		for _, rec := range r.List("notes") {
			ids = append(ids, rec.ID)
		}
		return nil
	}))
	return ids
}

func addNote(r *Records) error {
	r.Put("notes", r.NextID(""), json.RawMessage(`"new"`))
	return nil
}

// A write follows the same delivery table a job does, and `accepted` keeps it
// on every row.
//
// spec: entity-state / Atomic writes under faults
func TestRecordsAreKeptExactlyWhenTheBodyIsDeliveredOrAccepted(t *testing.T) {
	t.Parallel()
	for _, tc := range deliveryTable() {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			store := records.NewStore(0)
			x := recordsExchange(t, store, tc.attempt)
			require.NoError(t, x.Records(addNote), "a dropped write is not an error")
			assert.True(t, x.recordable)
			want := []string{"1"}
			if tc.delivered {
				want = []string{"1", "2"}
			}
			assert.Equal(t, want, noteIDs(t, store), tc.why)

			if tc.attempt == nil {
				return
			}
			accepted := *tc.attempt
			accepted.Accepted = true
			store = records.NewStore(0)
			require.NoError(t, recordsExchange(t, store, &accepted).Records(addNote))
			assert.Equal(t, []string{"1", "2"}, noteIDs(t, store), "accepted keeps the write")
		})
	}
}

// spec: entity-state / Atomic writes under faults
func TestRecordsOnARefusedRequest(t *testing.T) {
	t.Parallel()
	store := records.NewStore(0)

	x := recordsExchange(t, store, nil)
	x.claimed = false
	unknown := errors.New("unknown section")
	err := x.Records(func(r *Records) error { _ = addNote(r); return unknown })
	assert.Equal(t, unknown, err, "the handler's own error comes back unchanged")
	assert.False(t, x.claimed, "a refused write claims no attempt")
	require.NoError(t, x.Records(func(r *Records) error { r.List("notes"); return nil }))
	assert.False(t, x.claimed, "nor does a read")

	x.Fail("field.required", "name", "name is required")
	require.NoError(t, x.Records(addNote))
	assert.False(t, x.claimed)
	assert.Equal(t, []string{"1"}, noteIDs(t, store), "a request with an error finding writes nothing")
}

// spec: entity-state / Bounded records
func TestRecordsAtTheBound(t *testing.T) {
	t.Parallel()
	store := records.NewStore(1)
	x := recordsExchange(t, store, nil)
	assert.ErrorIs(t, x.Records(addNote), ErrRecordLimit)
	require.True(t, x.HasFinding(CodeStateLimitReached))
	assert.True(t, x.Failed())
	assert.Equal(t, []string{"1"}, noteIDs(t, store))

	// The seed itself does not fit.
	two := recordsExchange(t, records.NewStore(1), nil)
	two.Deps.Scenario = mustScenario(t, strings.Replace(seededScenario, `text: one}`, "text: one}\n        - {id: \"2\", text: two}", 1))
	assert.ErrorIs(t, two.Records(func(*Records) error { return nil }), ErrRecordLimit)
	assert.True(t, two.HasFinding(CodeStateLimitReached))
}

// spec: entity-state / Declared starting state
func TestRecordsUnavailable(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		with func(*Exchange)
		want string
	}{
		{"the entry did not opt in", func(x *Exchange) { x.stateful = nil }, CodeStateUnavailable},
		{"no store was composed", func(x *Exchange) { x.Deps.Records = nil }, CodeStateUnavailable},
		{"the namespace was not admitted", func(x *Exchange) { x.Fail(CodeNamespaceLimit, "", "full") }, CodeNamespaceLimit},
		{"the seed refuses at run time", func(x *Exchange) {
			x.Deps.Scenario = mustScenario(t, strings.Replace(seededScenario, `id: "1"`, `id: ""`, 1))
		}, CodeStateUnavailable},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			x := recordsExchange(t, records.NewStore(0), nil)
			tc.with(x)
			require.Error(t, x.Records(func(*Records) error { t.Error("fn must not run"); return nil }))
			assert.True(t, x.HasFinding(tc.want))
		})
	}

	x := recordsExchange(t, records.NewStore(0), nil)
	require.NoError(t, x.Records(func(*Records) error {
		assert.Error(t, x.Records(addNote), "a nested call is refused, not a deadlock")
		return nil
	}))
	assert.NoError(t, x.Records(addNote), "and the next one works")
}

// spec: entity-state / Declared starting state
func TestValidateScenarioChecksStateBlocks(t *testing.T) {
	t.Parallel()
	noSeed := statefulProfile(okHandler(`{}`))
	noSeed.Stateful = map[string]func(*scenario.ProviderEntry, *Records) error{"acme": nil}
	all := statefulProfile(okHandler(`{}`))
	all.Cancellable, all.Backgroundable = []string{"acme"}, []string{"acme"}

	tests := []struct {
		name    string
		profile Profile
		src     string
		want    string
	}{
		{"opted in", statefulProfile(okHandler(`{}`)), seededScenario, ""},
		{"opted in beside the other opt-ins", all, seededScenario, ""},
		{"not opted in", acmeProfile(okHandler(`{}`)), seededScenario, CodeStateUnsupported},
		{"opted in with no seed", noSeed, seededScenario, CodeStateUnsupported},
		{"a key the seed does not know", statefulProfile(okHandler(`{}`)),
			strings.Replace(seededScenario, "notes:", "note:", 1), CodeStateInvalid},
		{"a record the seed refuses", statefulProfile(okHandler(`{}`)),
			strings.Replace(seededScenario, `id: "1"`, `id: ""`, 1), CodeStateInvalid},
		{"no state block", acmeProfile(okHandler(`{}`)), "version: 1\nname: n\nproviders: {acme: {}}\n", ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			findings := ValidateScenario(mustScenario(t, tc.src), MustSet(tc.profile).Validators())
			if tc.want == "" {
				assert.Empty(t, findings)
				return
			}
			require.Len(t, findings, 1, "%+v", findings)
			assert.Equal(t, tc.want, findings[0].Code)
			assert.Equal(t, scenario.SeverityError, findings[0].Severity)
			assert.Equal(t, "providers.acme.state", findings[0].Path)
		})
	}
}

// spec: entity-state / Declared starting state
func TestNewSetChecksAndClonesStateful(t *testing.T) {
	t.Parallel()
	p := statefulProfile(okHandler(`{}`))
	set := MustSet(p)
	delete(p.Stateful, "acme")
	got, _ := set.Lookup("acme")
	assert.Contains(t, got.Stateful, "acme", "the Set holds its own map")

	p.Stateful["elsewhere"] = nil
	_, err := NewSet(p)
	require.ErrorContains(t, err, `Stateful names "elsewhere"`)
}

// Over HTTP: an instanced listener is stateful through its kind and keeps its
// own records, and a lost reply still leaves an accepted write behind.
//
// spec: entity-state / Isolated records
// spec: entity-state / Atomic writes under faults
func TestRecordsOverHTTP(t *testing.T) {
	t.Parallel()
	h := func(x *Exchange) Response {
		var n int
		if err := x.Records(func(r *Records) error {
			_ = addNote(r)
			n = len(r.List("notes"))
			return nil
		}); err != nil {
			return x.Reject(http.StatusInternalServerError, "test.records", "", "%v", err)
		}
		return Response{Status: 200, Body: []byte(strings.Repeat("n", n)), Label: "ok", FaultEligible: true}
	}
	primary := statefulProfile(h)
	fallback := primary
	fallback.Name, fallback.Kind = "acme_fallback", "acme"
	set := MustSet(primary, fallback)

	engine := &scriptedFaults{attempts: []scenario.FaultAttempt{
		{Kind: scenario.FaultCloseBeforeHeaders, Accepted: true},
		{Status: http.StatusTooManyRequests},
	}}
	deps := Deps{
		Scenario: mustScenario(t, seededScenario), Faults: engine, Records: records.NewStore(0),
		DelayMode: DelaySkip, Logger: slog.New(slog.DiscardHandler),
	}
	serve := func(name Name) func() (int, string) {
		p, _ := set.Lookup(name)
		srv := httptest.NewServer(p.Handler(deps))
		t.Cleanup(srv.Close)
		return func() (int, string) {
			resp, err := http.Post(srv.URL+"/v1/answer", "application/json", strings.NewReader(`{}`))
			if err != nil {
				return 0, ""
			}
			defer func() { _ = resp.Body.Close() }()
			b, _ := io.ReadAll(resp.Body)
			return resp.StatusCode, string(b)
		}
	}
	call := serve("acme")

	status, _ := call()
	assert.Zero(t, status, "the accepted attempt closes the connection")
	status, _ = call()
	assert.Equal(t, http.StatusTooManyRequests, status)
	status, body := call()
	assert.Equal(t, 200, status)
	assert.Equal(t, "nnn", body, "seed + the accepted write + this one; the 429 left nothing")

	_, body = serve("acme_fallback")()
	assert.Equal(t, "n", body, "the other instance has its own records, and no state block of its own")
}
