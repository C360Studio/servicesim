// Package records holds the entity state a profile reads back: what one
// request wrote, kept so a later request can be answered from it.
//
// It follows internal/jobs in the two things that matter. The bound REFUSES and
// never evicts, because an evicted record would turn a read of something the
// client successfully created into the vendor's 404. And state is keyed by
// namespace, so two tests sharing a process never see each other's records.
//
// It differs in one: the scope includes the scenario. A scenario supplies the
// records a scope starts with, so without it whichever scenario was called
// first would seed the records for all of them.
//
// Values are held exactly as written. They cannot be redacted without breaking
// the read-back, so nothing here logs, lists or quotes one (AGENTS.md house
// rule 4).
//
// This package sits below the provider seam and must never import it. It imports
// scenario only to name whose records a scope holds.
package records

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/c360studio/servicesim/scenario"
)

const (
	// DefaultMaxRecords bounds one namespace's live records when NewStore is
	// given no bound.
	DefaultMaxRecords = 1024

	// defaultNamespace is the lane a scope with no namespace belongs to.
	// provider, journal and jobs declare the same constant; this package cannot
	// import the first and has no other reason to import the rest.
	defaultNamespace = "default"
)

// ErrLimit reports that a transaction would leave its namespace holding more
// records than the bound. Nothing was written.
var ErrLimit = errors.New("records: namespace is at its record bound")

// Scope names one isolated set of records.
//
// Scenario is the loaded scenario itself, compared by identity, and not a name.
// A request spells a scenario by file name or not at all, and two files may
// declare the same name:, so a name would merge two scenarios or split one.
type Scope struct {
	Namespace string
	Scenario  *scenario.Scenario
	Entry     string
}

// Record is one stored value and the identifier it was stored under.
type Record struct {
	ID    string
	Value json.RawMessage
}

// Store is the process-wide set of record scopes. It is safe for concurrent
// use; transactions on one namespace run one at a time.
type Store struct {
	bound int

	mu     sync.Mutex
	spaces map[string]*space
}

// space is one namespace: every scope in it, under one lock and one bound.
type space struct {
	mu     sync.Mutex
	scopes map[Scope]*state
}

// state is one scope's records and its identifier counter. A state that has
// been installed in a space is never mutated; a transaction changes a clone.
type state struct {
	next        int
	collections map[string]*collection

	// spent holds deleted identifiers the counter has yet to reach, so NextID
	// can skip them. One the counter already passed needs no entry.
	//
	// shortcut: not counted against the bound, so a client that names its own numbered ids and deletes them grows this until a reset; bound it if a profile does that at volume.
	spent map[string]struct{}
}

// collection keeps its records in insertion order beside the lookup map, so no
// map iteration order ever reaches a caller.
type collection struct {
	order  []string
	values map[string]json.RawMessage
}

// NewStore returns an empty store holding at most bound records per namespace.
// A bound below one means [DefaultMaxRecords].
func NewStore(bound int) *Store {
	if bound < 1 {
		bound = DefaultMaxRecords
	}
	return &Store{bound: bound, spaces: make(map[string]*space)}
}

// Bound returns the effective per-namespace bound.
func (s *Store) Bound() int { return s.bound }

// Do runs fn as one transaction on scope.
//
// A scope seen for the first time since start or reset is filled by seed first;
// a nil seed leaves it empty. fn sees its own writes. They are kept, all
// together, only when fn returns nil, keep returns true and the bound holds.
// keep is asked only when fn changed something, and is asked before the bound
// is checked, so a write that is being dropped anyway is never refused.
//
// The error is seed's, fn's, or [ErrLimit]. A dropped write is not an error.
//
// shortcut: each writing transaction clones its scope, O(records); revisit if the default bound is raised past a few thousand.
func (s *Store) Do(scope Scope, seed, fn func(*Tx) error, keep func() bool) error {
	if scope.Namespace == "" {
		scope.Namespace = defaultNamespace
	}
	sp := s.space(scope.Namespace)
	sp.mu.Lock()
	defer sp.mu.Unlock()

	current, ok := sp.scopes[scope]
	if !ok {
		current = &state{}
		if seed != nil {
			tx := &Tx{base: current}
			if err := tx.run(seed); err != nil {
				return fmt.Errorf("seeding: %w", err)
			}
			current = tx.view()
		}
		if sp.count(scope)+current.count() > s.bound {
			return fmt.Errorf("seeding: %w", ErrLimit)
		}
		sp.scopes[scope] = current
	}

	tx := &Tx{base: current}
	if err := tx.run(fn); err != nil {
		return err
	}
	if tx.staged == nil || !keep() {
		return nil
	}
	if sp.count(scope)+tx.staged.count() > s.bound {
		return ErrLimit
	}
	sp.scopes[scope] = tx.staged
	return nil
}

// ResetIn drops one namespace's records. The next transaction there seeds again.
func (s *Store) ResetIn(namespace string) {
	if namespace == "" {
		namespace = defaultNamespace
	}
	sp := s.space(namespace)
	sp.mu.Lock()
	defer sp.mu.Unlock()
	clear(sp.scopes)
}

// Reset drops every namespace's records.
func (s *Store) Reset() {
	s.mu.Lock()
	spaces := slices.Collect(maps.Values(s.spaces))
	s.mu.Unlock()

	for _, sp := range spaces {
		sp.mu.Lock()
		clear(sp.scopes)
		sp.mu.Unlock()
	}
}

func (s *Store) space(namespace string) *space {
	s.mu.Lock()
	defer s.mu.Unlock()

	sp, ok := s.spaces[namespace]
	if !ok {
		sp = &space{scopes: make(map[Scope]*state)}
		s.spaces[namespace] = sp
	}
	return sp
}

// count totals the records in every scope of the namespace except one.
func (sp *space) count(except Scope) int {
	n := 0
	for scope, st := range sp.scopes {
		if scope != except {
			n += st.count()
		}
	}
	return n
}

func (st *state) count() int {
	n := 0
	for _, c := range st.collections {
		n += len(c.order)
	}
	return n
}

func (st *state) clone() *state {
	out := &state{
		next:        st.next,
		collections: make(map[string]*collection, len(st.collections)),
		spent:       maps.Clone(st.spent),
	}
	for name, c := range st.collections {
		out.collections[name] = &collection{order: slices.Clone(c.order), values: maps.Clone(c.values)}
	}
	return out
}

// used reports whether id names a record, or named one that was deleted before
// the counter reached it.
func (st *state) used(id string) bool {
	if _, ok := st.spent[id]; ok {
		return true
	}
	for _, c := range st.collections {
		if _, ok := c.values[id]; ok {
			return true
		}
	}
	return false
}

// mintable reports whether some prefix could still make NextID return id: it
// ends in a number the counter has yet to reach.
func (st *state) mintable(id string) bool {
	digits := id[len(strings.TrimRight(id, "0123456789")):]
	if digits == "" {
		return false
	}
	n, err := strconv.Atoi(digits)
	// Too long to parse still ends in a shorter number, so keep it.
	return err != nil || n > st.next
}

// Tx is one transaction's view of a scope. It is valid only until the function
// it was passed to returns; using it later panics, because by then another
// request may own the records.
type Tx struct {
	base   *state
	staged *state
	done   bool
}

func (tx *Tx) run(fn func(*Tx) error) error {
	defer func() { tx.done = true }()
	return fn(tx)
}

// view is the state reads answer from: the staged one once anything was written.
func (tx *Tx) view() *state {
	if tx.staged != nil {
		return tx.staged
	}
	return tx.base
}

func (tx *Tx) reading() *state {
	if tx.done {
		panic("records: a transaction was used after its function returned")
	}
	return tx.view()
}

func (tx *Tx) writing() *state {
	if st := tx.reading(); tx.staged == nil {
		tx.staged = st.clone()
	}
	return tx.staged
}

// Get returns a copy of the value stored under id, and whether there is one.
func (tx *Tx) Get(name, id string) (json.RawMessage, bool) {
	c := tx.reading().collections[name]
	if c == nil {
		return nil, false
	}
	v, ok := c.values[id]
	return bytes.Clone(v), ok
}

// List returns a copy of every record in a collection, in insertion order. It
// is never nil.
func (tx *Tx) List(name string) []Record {
	c := tx.reading().collections[name]
	if c == nil {
		return []Record{}
	}
	out := make([]Record, 0, len(c.order))
	for _, id := range c.order {
		out = append(out, Record{ID: id, Value: bytes.Clone(c.values[id])})
	}
	return out
}

// Put stores a copy of value under id. A new record goes last in its
// collection; replacing one keeps its place.
func (tx *Tx) Put(name, id string, value json.RawMessage) {
	st := tx.writing()
	c := st.collections[name]
	if c == nil {
		c = &collection{values: make(map[string]json.RawMessage)}
		st.collections[name] = c
	}
	if _, exists := c.values[id]; !exists {
		c.order = append(c.order, id)
	}
	c.values[id] = bytes.Clone(value)
}

// Delete removes a record and reports whether it was there.
func (tx *Tx) Delete(name, id string) bool {
	c := tx.reading().collections[name]
	if c == nil {
		return false
	}
	if _, exists := c.values[id]; !exists {
		return false
	}
	st := tx.writing()
	c = st.collections[name]
	if st.mintable(id) {
		if st.spent == nil {
			st.spent = make(map[string]struct{})
		}
		st.spent[id] = struct{}{}
	}
	delete(c.values, id)
	c.order = slices.DeleteFunc(c.order, func(have string) bool { return have == id })
	return true
}

// NextID advances the scope's counter and returns prefix followed by it in
// decimal, skipping any identifier a record in any collection has or had. A
// deleted record's identifier is never handed out again.
func (tx *Tx) NextID(prefix string) string {
	st := tx.writing()
	for {
		st.next++
		if id := prefix + strconv.Itoa(st.next); !st.used(id) {
			return id
		}
	}
}
