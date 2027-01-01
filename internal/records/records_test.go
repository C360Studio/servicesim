package records

import (
	"encoding/json"
	"errors"
	"fmt"
	"math/rand"
	"slices"
	"strconv"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/c360studio/servicesim/scenario"
)

var (
	happy = &scenario.Scenario{Name: "happy"}
	// twin is another scenario that declares the same name.
	twin = &scenario.Scenario{Name: "happy"}
	here = Scope{Namespace: "t-1", Scenario: happy, Entry: "acme"}
)

func always() bool { return true }
func never() bool  { return false }

func put(name, id, value string) func(*Tx) error {
	return func(tx *Tx) error { tx.Put(name, id, json.RawMessage(value)); return nil }
}

// dump renders one collection as "id=value" in list order.
func dump(t *testing.T, s *Store, scope Scope, name string) []string {
	t.Helper()
	out := []string{}
	require.NoError(t, s.Do(scope, nil, func(tx *Tx) error {
		for _, r := range tx.List(name) {
			out = append(out, r.ID+"="+string(r.Value))
		}
		return nil
	}, never))
	return out
}

// spec: entity-state / Deterministic records
func TestAnUpdateKeepsAPlaceAndADeleteThenPutDoesNot(t *testing.T) {
	t.Parallel()
	s := NewStore(0)
	for _, fn := range []func(*Tx) error{
		put("tasks", "b", "1"), put("tasks", "a", "2"), put("tasks", "c", "3"), put("tasks", "b", "4"),
	} {
		require.NoError(t, s.Do(here, nil, fn, always))
	}
	assert.Equal(t, []string{"b=4", "a=2", "c=3"}, dump(t, s, here, "tasks"))

	require.NoError(t, s.Do(here, nil, func(tx *Tx) error {
		assert.True(t, tx.Delete("tasks", "b"))
		assert.False(t, tx.Delete("tasks", "b"), "a second delete finds nothing")
		tx.Put("tasks", "b", json.RawMessage("5"))
		return nil
	}, always))
	assert.Equal(t, []string{"a=2", "c=3", "b=5"}, dump(t, s, here, "tasks"))
}

// spec: entity-state / Deterministic records
func TestNextIDSkipsLiveIdentifiersAndNeverReusesOne(t *testing.T) {
	t.Parallel()
	s := NewStore(0)
	seed := func(tx *Tx) error {
		tx.Put("sections", "1", json.RawMessage(`{}`))
		tx.Put("tasks", "3", json.RawMessage(`{}`))
		return nil
	}
	var got []string
	mint := func(tx *Tx) error {
		id := tx.NextID("")
		got = append(got, id)
		tx.Put("tasks", id, json.RawMessage(`{}`))
		return nil
	}
	require.NoError(t, s.Do(here, seed, mint, always))
	require.NoError(t, s.Do(here, seed, mint, always))
	require.NoError(t, s.Do(here, seed, func(tx *Tx) error { tx.Delete("tasks", "4"); return nil }, always))
	require.NoError(t, s.Do(here, seed, mint, always))
	// 1 and 3 are seeded; 4 was deleted but stays spent.
	assert.Equal(t, []string{"2", "4", "5"}, got)

	// The same holds for identifiers the counter did not mint and has yet to
	// reach, whatever prefix would spell them.
	require.NoError(t, s.Do(here, seed, func(tx *Tx) error {
		for _, id := range []string{"6", "n7", "x08"} {
			tx.Put("tasks", id, json.RawMessage(`{}`))
			tx.Delete("tasks", id)
		}
		assert.Equal(t, "7", tx.NextID(""), "6 was deleted")
		assert.Equal(t, "x09", tx.NextID("x0"), "x08 was deleted")
		return nil
	}, always))

	// Create-and-delete churn on minted identifiers must not accumulate state.
	require.NoError(t, s.Do(here, seed, func(tx *Tx) error {
		before := len(tx.view().spent)
		for range 100 {
			id := tx.NextID("")
			tx.Put("tasks", id, nil)
			tx.Delete("tasks", id)
		}
		assert.Len(t, tx.view().spent, before)
		return nil
	}, always))
}

// spec: entity-state / Atomic writes under faults
func TestATransactionThatIsNotKeptChangesNothing(t *testing.T) {
	t.Parallel()
	refused := errors.New("unknown section")
	tests := []struct {
		name    string
		fail    error
		keep    func() bool
		wantErr error
	}{
		{name: "the function refuses part way", fail: refused, keep: always, wantErr: refused},
		{name: "the write is dropped", keep: never},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			s := NewStore(0)
			require.NoError(t, s.Do(here, nil, put("tasks", "a", "1"), always))

			err := s.Do(here, nil, func(tx *Tx) error {
				tx.Put("tasks", tx.NextID("n"), json.RawMessage("2"))
				tx.Delete("tasks", "a")
				return tc.fail
			}, tc.keep)
			assert.Equal(t, tc.wantErr, err)
			assert.Equal(t, []string{"a=1"}, dump(t, s, here, "tasks"))

			// The counter is state too: the identifier the dropped write took is free.
			require.NoError(t, s.Do(here, nil, func(tx *Tx) error {
				assert.Equal(t, "n1", tx.NextID("n"))
				return nil
			}, always))
		})
	}
}

// spec: entity-state / Atomic writes under faults
func TestKeepIsAskedOnlyAboutAWrite(t *testing.T) {
	t.Parallel()
	s := NewStore(0)
	asked := 0
	keep := func() bool { asked++; return true }
	require.NoError(t, s.Do(here, nil, func(tx *Tx) error { tx.List("tasks"); tx.Delete("tasks", "x"); return nil }, keep))
	assert.Zero(t, asked, "a read, or a delete that finds nothing, decides nothing")
	require.NoError(t, s.Do(here, nil, put("tasks", "a", "1"), keep))
	assert.Equal(t, 1, asked)
}

// spec: entity-state / Isolated records
func TestScopesAreIndependentAndResetSeedsAgain(t *testing.T) {
	t.Parallel()
	s := NewStore(0)
	scopes := []Scope{
		here,
		{Namespace: "t-2", Scenario: here.Scenario, Entry: here.Entry},
		{Namespace: here.Namespace, Scenario: twin, Entry: here.Entry},
		{Namespace: here.Namespace, Scenario: here.Scenario, Entry: "other"},
	}
	for i, scope := range scopes {
		seed := put("tasks", "seeded", strconv.Itoa(i))
		require.NoError(t, s.Do(scope, seed, put("tasks", "written", strconv.Itoa(i)), always))
	}
	for i, scope := range scopes {
		assert.Equal(t, []string{fmt.Sprintf("seeded=%d", i), fmt.Sprintf("written=%d", i)}, dump(t, s, scope, "tasks"))
	}

	s.ResetIn(here.Namespace)
	assert.Equal(t, []string{"seeded=1", "written=1"}, dump(t, s, scopes[1], "tasks"), "another namespace is untouched")
	assert.Empty(t, dump(t, s, scopes[2], "tasks"), "every scenario in the namespace is dropped")
	require.NoError(t, s.Do(here, put("tasks", "seeded", "9"), func(tx *Tx) error {
		assert.Equal(t, []Record{{ID: "seeded", Value: json.RawMessage("9")}}, tx.List("tasks"))
		return nil
	}, never))

	s.Reset()
	assert.Empty(t, dump(t, s, scopes[1], "tasks"))
}

// spec: entity-state / Bounded records
func TestTheBoundCoversTheNamespaceAndRefusesOnlyGrowth(t *testing.T) {
	t.Parallel()
	s := NewStore(2)
	other := Scope{Namespace: here.Namespace, Scenario: here.Scenario, Entry: "other"}
	require.NoError(t, s.Do(here, nil, put("tasks", "a", "1"), always))
	require.NoError(t, s.Do(other, nil, put("tasks", "b", "1"), always))

	assert.ErrorIs(t, s.Do(here, nil, put("tasks", "c", "1"), always), ErrLimit)
	assert.Equal(t, []string{"a=1"}, dump(t, s, here, "tasks"), "nothing is evicted")
	assert.NoError(t, s.Do(here, nil, put("tasks", "c", "1"), never), "a dropped write is not refused")
	assert.NoError(t, s.Do(here, nil, put("tasks", "a", "2"), always), "an update at the bound")
	assert.NoError(t, s.Do(Scope{Namespace: "t-2"}, nil, put("tasks", "c", "1"), always), "another namespace")

	full := func(tx *Tx) error {
		for i := range 3 {
			tx.Put("tasks", strconv.Itoa(i), json.RawMessage("1"))
		}
		return nil
	}
	assert.ErrorIs(t, s.Do(Scope{Namespace: "t-3"}, full, func(*Tx) error { return nil }, always), ErrLimit,
		"a seed past the bound is refused, not truncated")
}

// Values are copied both ways, so a caller reusing a buffer cannot change state.
//
// spec: entity-state / Deterministic records
func TestValuesDoNotAlias(t *testing.T) {
	t.Parallel()
	s := NewStore(0)
	in := json.RawMessage(`"in"`)
	require.NoError(t, s.Do(here, nil, func(tx *Tx) error { tx.Put("tasks", "a", in); return nil }, always))
	in[1] = 'X'
	require.NoError(t, s.Do(here, nil, func(tx *Tx) error {
		got, ok := tx.Get("tasks", "a")
		require.True(t, ok)
		got[1] = 'Y'
		tx.List("tasks")[0].Value[1] = 'Z'
		return nil
	}, always))
	assert.Equal(t, []string{`a="in"`}, dump(t, s, here, "tasks"))
}

// spec: entity-state / Isolated records
func TestATransactionCannotOutliveItsFunction(t *testing.T) {
	t.Parallel()
	s := NewStore(0)
	var kept *Tx
	require.NoError(t, s.Do(here, nil, func(tx *Tx) error { kept = tx; return nil }, always))
	assert.Panics(t, func() { kept.List("tasks") })
	assert.Panics(t, func() { kept.Put("tasks", "a", nil) })

	assert.Panics(t, func() { _ = s.Do(here, nil, func(*Tx) error { panic("handler bug") }, always) })
	assert.NoError(t, s.Do(here, nil, put("tasks", "a", "1"), always), "a panic releases the namespace")
}

// spec: entity-state / Atomic writes under faults
func TestConcurrentTransactionsLoseNoUpdate(t *testing.T) {
	t.Parallel()
	s := NewStore(0)
	var wg sync.WaitGroup
	for range 64 {
		wg.Go(func() {
			assert.NoError(t, s.Do(here, nil, func(tx *Tx) error {
				n := 0
				if v, ok := tx.Get("counters", "n"); ok {
					n, _ = strconv.Atoi(string(v))
				}
				tx.Put("counters", "n", json.RawMessage(strconv.Itoa(n+1)))
				return nil
			}, always))
		})
	}
	wg.Wait()
	assert.Equal(t, []string{"n=64"}, dump(t, s, here, "counters"))
}

// TestHistoriesMatchAReferenceModel replays random histories against a plain
// slice: the requirement restated (insertion order, replace in place, all or
// nothing, refuse growth past the bound) with none of the store's machinery.
// The seed is fixed, so a failure reproduces.
//
// spec: entity-state / Deterministic records
// spec: entity-state / Atomic writes under faults
// spec: entity-state / Bounded records
func TestHistoriesMatchAReferenceModel(t *testing.T) {
	t.Parallel()
	const bound = 4
	rng := rand.New(rand.NewSource(40))
	var refusals, drops, kept int
	for history := range 300 {
		s := NewStore(bound)
		model := []string{}
		for step := range 30 {
			next := slices.Clone(model)
			at := func(id string) int {
				return slices.IndexFunc(next, func(e string) bool { return e[:1] == id })
			}
			keep := rng.Intn(4) != 0
			err := s.Do(here, nil, func(tx *Tx) error {
				for range 1 + rng.Intn(3) {
					id := string(rune('a' + rng.Intn(6)))
					i := at(id)
					if rng.Intn(3) == 0 {
						assert.Equal(t, i >= 0, tx.Delete("c", id))
						if i >= 0 {
							next = slices.Delete(next, i, i+1)
						}
						continue
					}
					v := strconv.Itoa(step)
					tx.Put("c", id, json.RawMessage(v))
					if i >= 0 {
						next[i] = id + "=" + v
					} else {
						next = append(next, id+"="+v)
					}
				}
				return nil
			}, func() bool { return keep })

			switch {
			case !keep:
				drops++
				require.NoError(t, err)
			case len(next) > bound:
				refusals++
				require.ErrorIs(t, err, ErrLimit)
			default:
				kept++
				require.NoError(t, err)
				model = next
			}
			require.Equal(t, model, dump(t, s, here, "c"), "history %d step %d", history, step)
		}
	}
	// Without these the model could agree because nothing interesting happened.
	assert.Positive(t, refusals)
	assert.Positive(t, drops)
	assert.Positive(t, kept)
}
