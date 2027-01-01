package provider

import (
	"fmt"
	"io/fs"
	"maps"
	"net/http"
	"slices"
	"strings"

	"github.com/c360studio/servicesim/scenario"
)

// Finding codes the framework seam raises. See handle.go's Code* block for
// the ones the shared lifecycle already owned before this unit.
const (
	// CodeHandlerPanic is recorded when a route handler panics with anything
	// other than http.ErrAbortHandler. The panic is converted to a
	// RefuseInternal 500 in the profile's own error shape rather than
	// reaching the client as a connection reset with no status and no body
	// (verified: HTTP 000, before this finding existed).
	CodeHandlerPanic = "handler.panic"

	// CodeRefusalEmptyBody is recorded when a Profile's ErrorBody returns no
	// bytes for a Refusal. The response is still served, with whatever
	// ErrorBody returned (nothing): NewSet already refuses a Profile with a
	// nil ErrorBody outright, so a runtime empty body means the function is
	// present but returned nothing for this particular Refusal — a profile
	// bug worth surfacing, not a reason to invent a body the profile never
	// asked to send.
	CodeRefusalEmptyBody = "refusal.empty_body"

	// CodeStreamGrammarMissing is recorded when a Response.Stream declares an
	// empty Grammar. Handle refuses the request as RefuseInternal: an open
	// grammar vocabulary (see Stream.Grammar) means the framework can no
	// longer default a missing value to one dialect's framing, so a profile
	// that forgets to set it must fail loudly rather than silently inherit
	// behaviour that was never asked for.
	CodeStreamGrammarMissing = "stream.grammar_missing"
)

// RefusalKind names one of the framework-generated refusals a Profile renders
// in its vendor's own error shape.
type RefusalKind string

// The five refusal kinds. The proposal that designed this seam
// (docs/proposals/framework-seam.md) lists four; RefuseRequest is the
// compiler-settled fifth, added in this unit for [Exchange.Reject] (Phase 10
// unit 2 §4): a rejected request needs its own kind so a profile can render
// the vendor's validation-error envelope from [Refusal.X]'s Findings, which
// is exactly what each in-tree profile's own errorResponse already does.
const (
	// RefuseNotFound is raised for a path no route serves.
	RefuseNotFound RefusalKind = "not_found"

	// RefuseMethodNotAllowed is raised for a known path with an unsupported
	// method. Refusal.Allow carries the sorted list of methods the path does
	// support.
	RefuseMethodNotAllowed RefusalKind = "method_not_allowed"

	// RefuseScenarioUnknown is raised when a request's /x/<scenario> prefix
	// names a scenario this process does not serve, or names none where
	// there is no default. It is the one kind that may be raised outside any
	// request the profile could handle — see Refusal.X.
	RefuseScenarioUnknown RefusalKind = "scenario_unknown"

	// RefuseInternal is raised when a handler panics with anything other
	// than http.ErrAbortHandler, and when a Response declares a Stream with
	// an empty Grammar.
	RefuseInternal RefusalKind = "internal"

	// RefuseRequest is raised by [Exchange.Reject] for a request rejected on
	// its own terms — a missing field, a bad enum value, a missing
	// credential. Status is always supplied by the caller; Refuse's
	// Kind-to-Status default does not cover this kind, because no one status
	// is right for every rejection.
	RefuseRequest RefusalKind = "request"
)

// Refusal describes a framework-generated refusal a Profile renders in its
// vendor's own error shape, through Profile.ErrorBody.
type Refusal struct {
	Kind RefusalKind

	// Status is the HTTP status the refusal serves. Profile.Refuse fills it
	// from Kind when zero, for every kind except RefuseRequest, whose caller
	// always supplies one.
	Status int

	// Allow is the sorted list of methods a path supports, set only for
	// RefuseMethodNotAllowed.
	Allow []string

	// X is the request this refusal answers, or nil when the refusal was
	// raised outside any request a profile could handle — today, that is
	// exactly RefuseScenarioUnknown answered before any listener resolved a
	// scenario. Every other kind always carries one.
	X *Exchange
}

// Profile is the registration record a Set is built from: everything the
// framework needs to serve one simulated vendor. Every field cites the
// composition-layer enumeration site it replaces (docs/proposals/
// framework-seam.md, "The Profile registration record"); a field that
// cannot cite one is not added.
type Profile struct {
	// Name is the listener's identity: the base-URL env prefix
	// (<NAME>_BASE_URL), the flag/env port name (-<name>-port,
	// SERVICESIM_<NAME>_PORT), and the journal's "provider" field.
	Name Name

	// Kind is the handler implementation this profile is an instance OF.
	// Empty means Name. It is the forward-looking field for an
	// OpenAI-compatible shape served as several distinct listeners from one
	// handler; see the package design's "Kind" discussion.
	//
	// Threaded (Phase 10 unit 8): two instances of one Kind (Kind != Name,
	// single entry, accepted by NewSet — see "instancing" in Validate's doc
	// comment) draw on INDEPENDENT fault counters, and each may script its
	// own fault plan under its own scenario block, addressed by its own
	// Name — the failover shape instancing exists for ("openai" scripts a
	// 429, "openai_fallback" scripts nothing and serves 200) needs both.
	// namespacedRoutes (profile.go) is the one place this is done, called
	// from both composition points that must agree: (*Set).Routes, which is
	// what the fault engine registers a plan and a counter under, and
	// Profile.Handler, which is what builds the mux a request is actually
	// routed through — so x.Route.FaultKey a request's cursor and fault key
	// are drawn from is already the namespaced value by the time resolveLane
	// (lane.go) runs, and Handle itself needs no Kind-awareness of its own.
	// The plan itself prefers the instance's own scenario block (by Name)
	// and falls back to the Kind's shared block only when the instance
	// declares none of its own (see instanceFault). A profile whose Kind is
	// empty or equals its own Name — every profile registered before Kind
	// existed, and all four reference profiles today — is untouched:
	// namespacedRoutes is a no-op copy for it, so the FaultKey it declares
	// is exactly the key the engine registers and the key a request draws
	// on, byte for byte.
	Kind string

	// Title is the human-readable vendor name: "Exa", "Perplexity", "MCP" —
	// flag usage text, --help, the docs index.
	Title string

	// Summary is one clause for the --help banner.
	Summary string

	// Port is the default listener port. Zero asks the OS for an ephemeral
	// one.
	Port int

	// Handlers maps a Route.Pattern to the handler serving it.
	Handlers map[string]Handler

	// Routes are every route this profile serves, each carrying the fault
	// budget it draws on.
	Routes []Route

	// Validators are this profile's projection validators, keyed by scenario
	// ENTRY KIND — one listener may contribute several (Perplexity's Sonar
	// and Agent surfaces today).
	Validators map[string]Validator

	// Cancellable names the entry kinds — keys of Validators, or the
	// profile's own kind when it declares none — whose jobs this profile's
	// routes can cancel: the entries on which a scenario's `cancel:` block is
	// accepted. Nil means none, and [ValidateScenario] then rejects a
	// `cancel:` block on every entry of this profile with
	// [CodeCancelUnsupported]. That is the default on purpose: a profile with
	// no create-then-poll lifecycle sets nothing and fails closed.
	//
	// Naming an entry is a promise the profile keeps in Go: its poll route
	// selects with [SelectPollTurn], and a cancel route decides with
	// [CancelJob]. NewSet refuses a name that is not one of the profile's own
	// entry kinds. It replaces the per-validator rejection every profile
	// without a cancel had to remember to call, which an out-of-tree profile
	// could not call at all.
	Cancellable []string

	// Backgroundable names the entry kinds — keys of Validators, or the
	// profile's own kind when it declares none — on which this profile serves
	// a background lifecycle: the entries on which a scenario's `background:`
	// block is accepted. Nil means none, and [ValidateScenario] then rejects a
	// `background:` block on every entry of this profile with
	// [CodeBackgroundUnsupported]. That is the default on purpose, as it is
	// for Cancellable: a profile with no background lifecycle sets nothing and
	// fails closed.
	//
	// Naming an entry is a promise the profile keeps in Go: its create route
	// mints a job with [MintJob] when a request asks for the background
	// lifecycle, and its retrieve route selects the job's snapshot from
	// background.turns with [SelectPollTurn], passing background.cancel as the
	// cancel script. NewSet refuses a name that is not one of the profile's own
	// entry kinds. A kind may be named here and in Cancellable both; the two
	// are independent, and an entry-level `cancel:` is no cancel of a
	// background job. A `cancel:` nested in the background block is a third
	// opt-in, [Profile.BackgroundCancellable]: naming an entry here accepts its
	// background: block and nothing nested in it.
	//
	// The profile owes three more things, and missing any of them fails
	// silently: the scenario loads clean and the retrieve serves the wrong
	// thing.
	//
	//   - The retrieve's Route.Fault returns the first background.turns[i].Fault
	//     that HasAttempts, under a FaultKey of the retrieve's own. [TurnFault]
	//     reads only the entry's own turns, so wired here it leaves a
	//     background turn's `fault:` unapplied and applies the create's plan to
	//     retrieves.
	//   - The retrieve's LaneFrom keys its lane by job ([LaneFromPath] plus the
	//     path wildcard's name) and by nothing else — the entry's turn_key
	//     keys the create, never the retrieve — and its Entry is the create's.
	//     Without LaneFrom every job in a namespace shares one cursor, and one
	//     job's retrieve is served another job's snapshot.
	//   - The validator decodes background.turns with [scenario.DecodeStrict]
	//     and a path of its own: [scenario.Turn.DecodeProjection] writes
	//     providers.<name>.turns[i] into its errors, which is the wrong address
	//     for a background turn.
	//
	// The framework does NOT check a background turn's `when.route:` against
	// the entry's [RouteLister], as it does the entry's own turns and its
	// cancel.turns. An entry's turns and its background scripts are selected
	// by different routes — the create and the retrieve — so the one route
	// list the entry's validator offers would accept, in either script, a
	// route that never selects it, and the turn would load clean and never
	// fire. The opted-in profile's own Validator checks the routes of
	// background.turns and background.cancel.turns against its retrieve route
	// alone. A profile that registers no Validators and names its own kind
	// here gets the framework's no-op validator, so nothing checks the
	// background scripts at all: register a Validator before opting in.
	Backgroundable []string

	// BackgroundCancellable names the entry kinds — keys of Validators, or the
	// profile's own kind when it declares none — whose background jobs this
	// profile's routes can cancel: the entries on which a `cancel:` block
	// nested in a scenario's `background:` block is accepted. Nil means none,
	// and [ValidateScenario] then rejects that nested block on every entry of
	// this profile with [CodeBackgroundCancelUnsupported]. That is the default
	// on purpose, as it is for Cancellable and Backgroundable: a profile whose
	// background lifecycle has no cancel sets nothing and fails closed.
	//
	// Naming an entry is a promise the profile keeps in Go: a cancel route
	// with a FaultKey and a per-job LaneFrom of its own, whose Route.Fault
	// returns background.cancel.fault, decides each cancel with [CancelJob]
	// over background.turns and background.cancel, its pollRoute the
	// retrieve's FaultKey. NewSet refuses a name that is not one of the
	// profile's own entry kinds, and one not also named in Backgroundable:
	// the nested block lives inside a background: block that such an entry
	// rejects, so the name would opt in nothing.
	BackgroundCancellable []string

	// Stateful names the entry kinds — keys of Validators, or the profile's own
	// kind when it declares none — whose handlers keep entity state through
	// [Exchange.Records]. Nil means none: Records then fails on every entry, and
	// [ValidateScenario] rejects a `state:` block with [CodeStateUnsupported].
	//
	// The function decodes the entry's `state:` block
	// ([scenario.ProviderEntry.State], with [scenario.DecodeStrict]) and writes
	// the records a scope starts with. It runs once at load, where its error is
	// a [CodeStateInvalid] finding, and again on the first use of each scope
	// after start or a reset, so it must depend on nothing but the entry. It is
	// called only for an entry that has the block; without one a scope starts
	// empty. Its error is shown in the startup log, so say what is wrong
	// without quoting a value. A nil function opts the entry in with no starting state, and a
	// `state:` block on it is still rejected.
	//
	// Naming an entry also owes the contract bundle a `behaviours:` list: the
	// documented source of each rule by which a write changes a later read.
	// testkit.ValidateProfile fails a stateful profile without one.
	Stateful map[string]func(e *scenario.ProviderEntry, r *Records) error

	// ErrorBody renders a Refusal in this vendor's own error shape. REQUIRED:
	// NewSet refuses a Profile whose ErrorBody is nil (house rule 3 — an
	// unmatched path, method, provider or scenario must never answer with an
	// empty body).
	ErrorBody func(Refusal) []byte

	// DefaultAuth is the mode an entry with no auth: block of its own gets.
	// Empty means scenario.AuthRequired. It is per profile and deliberately
	// opposite in-tree: MCP defaults optional, the three research profiles
	// default required — see [Exchange.AuthPolicy] and internal/server's
	// relaxAuth, which consults this field rather than flattening every
	// profile to one strict-auth behaviour.
	DefaultAuth scenario.AuthMode

	// Announce runs once, at Handler construction, for a startup line that is
	// a property of the simulated API rather than of any request —
	// Perplexity's Sonar sunset date is the shipped example. Nil means
	// nothing is announced.
	Announce func(Deps)

	// Contracts is this profile's golden fixtures, provenance record and
	// README, as an fs.FS (house rule 1: a profile ships its contract —
	// testkit.ValidateProfile fails a nil Contracts, with no exception). The
	// four reference profiles each embed their own bundle
	// (profiles/<name>/contracts, //go:embed contracts) and pass a sub-FS
	// rooted at it; an out-of-tree profile does the same beside its own
	// package. contracts.Read/Goldens/Provenance/ProviderSpec/OldestVerified
	// and contracts.Conform all take this field's value directly.
	Contracts fs.FS

	// Hosts are the vendor's real hostnames — never dialled, and what
	// scripts/lint-no-live-hosts.sh (and, out of tree, testkit.AssertNoLiveHosts
	// in a later unit) refuses a fixture or a Go default for naming.
	Hosts []string

	// DerivedIDs are response JSON paths whose value is derived per call (an
	// attempt-varying request/response identifier). A golden compare prunes
	// them only when a caller opts in — testkit.AssertGoldenJSON/SSE ignore
	// nothing by default — by passing testkit.GoldenDerivedIDs(paths...),
	// most often sourced from this field through provider.Set.DerivedIDs and
	// testkit.Sim.DerivedIDs rather than named by hand.
	DerivedIDs []string

	// StreamDerivedIDs are the same, for paths inside a decoded SSE frame
	// rather than an ordinary response body.
	StreamDerivedIDs []string

	// CredentialNames are this vendor's credential header or JSON-body
	// property names, merged into redaction at composition (house rule 4).
	CredentialNames []string
}

// maxProfileNameLen bounds Profile.Name. It is well inside a URL path
// segment or a shell flag's practical length, and existing names (the
// longest in tree is "perplexity", ten characters) are nowhere near it.
const maxProfileNameLen = 63

// validProfileName reports whether name is flag- and path-safe: one lowercase
// letter, then any number of lowercase letters, digits, '-' or '_'. It is the
// shape a "-<name>-port" flag and a "/n/<namespace>" path segment both need,
// and it matches [ValidNamespace]'s character class with the added
// requirement that the first character is a letter — Name feeds an
// identifier position (a flag name, an env var suffix) that ValidNamespace's
// own callers do not.
func validProfileName(name Name) bool {
	s := string(name)
	if s == "" || len(s) > maxProfileNameLen {
		return false
	}
	if s[0] < 'a' || s[0] > 'z' {
		return false
	}
	for i := 1; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'a' && c <= 'z', c >= '0' && c <= '9', c == '-', c == '_':
		default:
			return false
		}
	}
	return true
}

// Validate reports the first reason p may not be registered. NewSet calls it
// for every profile before any cross-profile check runs, so one bad profile
// is named precisely instead of folding into a generic NewSet failure.
//
// It does not check anything that needs comparing p against its siblings —
// duplicate names, duplicate ports, an entry kind claimed by two different
// Kinds — because Validate has no siblings to compare against; NewSet checks
// those itself once every profile has passed this.
func (p Profile) Validate() error {
	if p.ErrorBody == nil {
		return fmt.Errorf("provider: profile %q: ErrorBody is required (house rule 3: "+
			"an unmatched path, method or scenario must render a provider-shaped body, never an empty one)", p.Name)
	}
	if len(p.Handlers) == 0 {
		return fmt.Errorf("provider: profile %q: Handlers is empty", p.Name)
	}
	if len(p.Routes) == 0 {
		return fmt.Errorf("provider: profile %q: Routes is empty", p.Name)
	}
	for _, rt := range p.Routes {
		if rt.FaultKey == "" {
			return fmt.Errorf("provider: profile %q: route %q declares no FaultKey", p.Name, rt.Pattern)
		}
		if p.Handlers[rt.Pattern] == nil {
			return fmt.Errorf(
				"provider: profile %q: route %q has no entry in Handlers (house rule 3: a registered "+
					"route must never serve an empty body)", p.Name, rt.Pattern)
		}
	}
	for pattern := range p.Handlers {
		if !slices.ContainsFunc(p.Routes, func(rt Route) bool { return rt.Pattern == pattern }) {
			return fmt.Errorf(
				"provider: profile %q: Handlers has an entry for %q with no matching Route; "+
					"it would be registered and silently unreachable", p.Name, pattern)
		}
	}
	if !validProfileName(p.Name) {
		return fmt.Errorf(
			"provider: profile %q: Name must be flag- and path-safe: one lowercase letter then "+
				"lowercase letters, digits, '-' or '_'", p.Name)
	}
	switch p.DefaultAuth {
	case "", scenario.AuthRequired, scenario.AuthOptional:
	default:
		return fmt.Errorf("provider: profile %q: DefaultAuth %q must be \"\", %q or %q",
			p.Name, p.DefaultAuth, scenario.AuthRequired, scenario.AuthOptional)
	}
	own := p.entryValidators()
	for _, name := range p.Cancellable {
		if _, ok := own[name]; !ok {
			return fmt.Errorf(
				"provider: profile %q: Cancellable names %q, which is not one of its entry kinds (%s); "+
					"only an entry this profile serves can accept a cancel: block",
				p.Name, name, strings.Join(slices.Sorted(maps.Keys(own)), ", "))
		}
	}
	for _, name := range p.Backgroundable {
		if _, ok := own[name]; !ok {
			return fmt.Errorf(
				"provider: profile %q: Backgroundable names %q, which is not one of its entry kinds (%s); "+
					"only an entry this profile serves can accept a background: block",
				p.Name, name, strings.Join(slices.Sorted(maps.Keys(own)), ", "))
		}
	}
	for _, name := range p.BackgroundCancellable {
		if _, ok := own[name]; !ok {
			return fmt.Errorf(
				"provider: profile %q: BackgroundCancellable names %q, which is not one of its entry kinds (%s); "+
					"only an entry this profile serves can accept a cancel: under background:",
				p.Name, name, strings.Join(slices.Sorted(maps.Keys(own)), ", "))
		}
		if !slices.Contains(p.Backgroundable, name) {
			return fmt.Errorf(
				"provider: profile %q: BackgroundCancellable names %q, which Backgroundable does not; a cancel: "+
					"under background: is accepted only inside a background: block, which that entry rejects, so "+
					"the name opts in nothing",
				p.Name, name)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(p.Stateful)) {
		if _, ok := own[name]; !ok {
			return fmt.Errorf(
				"provider: profile %q: Stateful names %q, which is not one of its entry kinds (%s); "+
					"only an entry this profile serves can keep entity state",
				p.Name, name, strings.Join(slices.Sorted(maps.Keys(own)), ", "))
		}
	}
	if p.Kind != "" && p.Kind != string(p.Name) && len(p.Validators) > 1 {
		return fmt.Errorf(
			"provider: profile %q: instances kind %q but declares %d entry kinds; "+
				"v0.5.0 supports instancing only for a single-entry profile (refusing rather than guessing "+
				"how the secondary entries rename)",
			p.Name, p.Kind, len(p.Validators))
	}
	return nil
}

// effectiveKind returns p.Kind, defaulting to p.Name — the same default
// AuthPolicy documents for Kind in general.
func (p Profile) effectiveKind() string {
	if p.Kind != "" {
		return p.Kind
	}
	return string(p.Name)
}

// entryValidators is p.Validators, or — for a profile that registers none —
// a single no-op validator under p's effective kind. A profile with no
// projection validation of its own still OWNS its scenario entry kind: the
// scenario block named after it is served by its handlers, so
// ValidateScenario must not report that kind as unimplemented, the
// unscripted-profile check must not report a scripted block as missing, and
// NewSet's duplicate-kind refusal must still see the claim. The review of
// unit 3 found the simplest possible foreign profile (fifteen lines, no
// Validators) drawing scenario.provider.unimplemented AND
// scenario.profile.unscripted for a block that demonstrably applied — this
// is what closes that.
func (p Profile) entryValidators() map[string]Validator {
	if len(p.Validators) > 0 {
		return p.Validators
	}
	return map[string]Validator{p.effectiveKind(): noopValidator{}}
}

// noopValidator is the validator a profile without projection validation
// registers under its own entry kind: it decodes nothing and finds nothing,
// so the kind reads as implemented (it is — the profile's handlers serve it)
// while every check that needs a real projection decode is left to profiles
// that declare one.
type noopValidator struct{}

// ValidateProjections reports nothing: this profile validates no projection
// body of its own.
func (noopValidator) ValidateProjections(*scenario.Scenario, *scenario.ProviderEntry) []scenario.Finding {
	return nil
}

// ProjectionKeys reports nothing: there is no decode struct behind a
// no-op validator for a doc cross-check to name keys from.
func (noopValidator) ProjectionKeys() []string { return nil }

// Handler builds this profile's listener handler over d, through NewMux. It
// is what every reference profile's <pkg>.New did before this unit; <pkg>.New
// is now a deprecated one-line wrapper over Profile().Handler(d).
//
// d is normalised once here (NewMux normalises again, idempotently) so
// Announce — if set — observes the same defaulted Deps every request does.
//
// MuxSpec.Routes is namespacedRoutes(p), not p.Routes verbatim (Phase 10
// unit 8): an instanced profile's (Kind != Name) requests must draw their
// cursor and fault key from the SAME namespaced string (*Set).Routes
// registered the fault engine's plan and counter under, and this is where
// that agreement is made structural rather than coincidental — every
// x.Route a handler or resolveLane ever sees already carries it.
func (p Profile) Handler(d Deps) http.Handler {
	d = d.Normalized()
	d.CredentialNames = mergeCredentialNames(d.CredentialNames, p.CredentialNames)
	if p.Announce != nil {
		p.Announce(d)
	}
	handlers := make(map[string]Handler, len(p.Handlers))
	for pattern, h := range p.Handlers {
		handlers[pattern] = installProfile(p, h)
	}
	return NewMux(d, p.Name, p.Refuse, MuxSpec{Routes: namespacedRoutes(p), Handlers: handlers})
}

// mergeCredentialNames appends p's own declared vocabulary to whatever the
// caller's Deps already carries.
//
// A profile must never be served under a handler that does not know its own
// vendor-declared credential names, regardless of who built Deps. Set-based
// composition (internal/server, testkit.Start) already passes the Set-wide
// union — (*Set).CredentialNames() — as Deps.CredentialNames, so appending
// p's own names again there is a harmless, idempotent superset: extra
// vocabulary is deduplicated by isCredentialName's normalised-name lookup
// the moment it reaches internal/redact. What this closes is the hand-built
// idiom testkit.NewJournal/NewJobs document
// (p.Handler(provider.Deps{Scenario: s, Faults: set.Faults(s), Journal:
// testkit.NewJournal()})), which carries no CredentialNames at all: without
// this merge, a profile served that way masks nothing beyond
// internal/redact's own fixed tables, no matter what the profile itself
// declares.
func mergeCredentialNames(existing, own []string) []string {
	if len(own) == 0 {
		return existing
	}
	return append(slices.Clone(existing), own...)
}

// installProfile wraps h so every Exchange it receives carries this
// profile's ErrorBody, DefaultAuth, effective Kind and Stateful map (see the
// Exchange fields' own doc comments) before the handler runs — what
// [Exchange.Reject], [Exchange.AuthPolicy], [Exchange.EntryFor] and
// [Exchange.Records] read and cannot otherwise reach, since Handle's own signature carries only the profile's Name, not
// the Profile itself. It wraps the ROUTE handlers only: NewMux's own
// built-in 404/405/panic refusals call p.Refuse directly through a bound
// closure and never read these fields.
func installProfile(p Profile, h Handler) Handler {
	kind := p.effectiveKind()
	return func(x *Exchange) Response {
		x.errorBody = p.ErrorBody
		x.defaultAuth = p.DefaultAuth
		x.kind = kind
		x.stateful = p.Stateful
		return h(x)
	}
}

// defaultRefusalStatus is the HTTP status [Profile.Refuse] fills in for a
// Refusal whose Status is zero. RefuseRequest has none: no single status is
// right for every rejection, and its caller ([Exchange.Reject]) always
// supplies one.
func defaultRefusalStatus(kind RefusalKind) int {
	switch kind {
	case RefuseNotFound:
		return http.StatusNotFound
	case RefuseMethodNotAllowed:
		return http.StatusMethodNotAllowed
	case RefuseScenarioUnknown:
		return http.StatusNotFound
	case RefuseInternal:
		return http.StatusInternalServerError
	default:
		return 0
	}
}

// Refuse renders r through p.ErrorBody, filling r.Status from r.Kind when
// zero (see defaultRefusalStatus).
//
// An empty return is not papered over with an invented body: NewSet already
// refuses a Profile whose ErrorBody is nil outright (house rule 3's
// registration-time half), so a runtime empty body means ErrorBody is
// present but chose to return nothing for this particular Refusal — a
// profile bug, not a framework hole. It is journaled as
// [CodeRefusalEmptyBody] when r.X is non-nil, and served as-is either way:
// inventing a `{}` here would hide the bug behind a body that looks
// intentional.
func (p Profile) Refuse(r Refusal) []byte {
	if r.Status == 0 {
		r.Status = defaultRefusalStatus(r.Kind)
	}
	var body []byte
	if p.ErrorBody != nil {
		body = p.ErrorBody(r)
	}
	if len(body) == 0 && r.X != nil {
		r.X.Warn(CodeRefusalEmptyBody, "",
			"profile %q's ErrorBody returned no bytes for refusal kind %q", p.Name, r.Kind)
	}
	return body
}

// cloneProfileFields returns p with every reference-typed field replaced by
// an independent copy: Handlers, Validators and Stateful (maps.Clone), and Routes,
// Cancellable, Backgroundable, BackgroundCancellable, Hosts, DerivedIDs,
// StreamDerivedIDs and CredentialNames (slices.Clone).
// Contracts (an fs.FS), ErrorBody, Announce and each Route's own Fault func
// are left shared — a func value and an fs.FS expose no mutable state a
// caller could reach through the clone, unlike a map or a slice's backing
// array.
//
// NewSet calls this once per profile as it is registered, so a caller
// mutating the Profile value it passed in — its own Handlers map, say —
// after NewSet returns cannot reach what the Set stores. All and Lookup call
// it again on the way OUT, so a caller mutating what either returned cannot
// reach the Set's own copy, and two separate calls to All (or Lookup) return
// two copies that cannot reach each other either: "a caller mutating the
// slice it got back must not be able to reach the Set's own copy" (this
// file's own doc comment on Set) holds in both directions, not only in.
func cloneProfileFields(p Profile) Profile {
	p.Handlers = maps.Clone(p.Handlers)
	p.Validators = maps.Clone(p.Validators)
	p.Stateful = maps.Clone(p.Stateful)
	p.Routes = slices.Clone(p.Routes)
	p.Cancellable = slices.Clone(p.Cancellable)
	p.Backgroundable = slices.Clone(p.Backgroundable)
	p.BackgroundCancellable = slices.Clone(p.BackgroundCancellable)
	p.Hosts = slices.Clone(p.Hosts)
	p.DerivedIDs = slices.Clone(p.DerivedIDs)
	p.StreamDerivedIDs = slices.Clone(p.StreamDerivedIDs)
	p.CredentialNames = slices.Clone(p.CredentialNames)
	return p
}

// Set is an ordered, validated, immutable registry of profiles — the ONLY
// input to composition. There is no package-level registry and no init():
// registration is an explicit value built at the composition root (house
// rule 6), and registration order is load-bearing (house rule 2) — a map
// range would make listener order, and any message listing profiles, differ
// between runs.
type Set struct {
	profiles []Profile
	byName   map[Name]Profile
}

// NewSet validates every profile and the registry as a whole, and refuses
// rather than builds a Set it cannot vouch for. Each profile is checked with
// [Profile.Validate] first; NewSet itself then checks what only comparing
// profiles against each other can find: duplicate names, duplicate non-zero
// ports, and one scenario entry kind claimed by two different Kinds
// (same-Kind duplicates — two instances of one Kind — are accepted).
func NewSet(ps ...Profile) (*Set, error) {
	s := &Set{byName: make(map[Name]Profile, len(ps))}
	ports := make(map[int]Name, len(ps))
	kindOf := make(map[string]string, len(ps)) // entry kind -> the Kind that claimed it

	for _, p := range ps {
		if err := p.Validate(); err != nil {
			return nil, err
		}
		// Cloned once here, after validation and before storage: p (the
		// caller's own value) still shares its Handlers/Validators/Routes
		// with whatever the caller holds, and the Set must never be
		// mutable through that shared reference (see cloneProfileFields).
		p = cloneProfileFields(p)
		if _, dup := s.byName[p.Name]; dup {
			return nil, fmt.Errorf("provider: NewSet: duplicate profile name %q", p.Name)
		}
		if p.Port != 0 {
			if other, dup := ports[p.Port]; dup {
				return nil, fmt.Errorf("provider: NewSet: profiles %q and %q both claim port %d", other, p.Name, p.Port)
			}
			ports[p.Port] = p.Name
		}

		kind := p.effectiveKind()
		for ek := range p.entryValidators() {
			if owner, claimed := kindOf[ek]; claimed && owner != kind {
				return nil, fmt.Errorf(
					"provider: NewSet: scenario entry kind %q is claimed by both profile kind %q and %q; "+
						"two implementations of one scenario vocabulary is exactly the ambiguity registration must refuse",
					ek, owner, kind)
			}
			kindOf[ek] = kind
		}

		s.profiles = append(s.profiles, p)
		s.byName[p.Name] = p
	}
	return s, nil
}

// MustSet is [NewSet], panicking on error — for main() only, the way
// regexp.MustCompile is: a composition root that cannot vouch for its own
// registered profiles has no better answer than failing immediately.
func MustSet(ps ...Profile) *Set {
	s, err := NewSet(ps...)
	if err != nil {
		// err's own message already starts with "provider: " (every
		// NewSet/Validate failure is built that way), so panicking with
		// err.Error() directly avoids a doubled "provider: provider: " prefix.
		panic(err.Error())
	}
	return s
}

// All returns every registered profile, in registration order. It returns a
// deep clone: a Set is immutable, and a caller mutating anything it got
// back — the top-level slice, or a returned Profile's own Handlers,
// Routes, Validators or any of its other reference-typed fields — must not
// be able to reach the Set's own copy (see cloneProfileFields).
func (s *Set) All() []Profile {
	out := make([]Profile, len(s.profiles))
	for i, p := range s.profiles {
		out[i] = cloneProfileFields(p)
	}
	return out
}

// Names returns every registered profile's Name, in registration order.
func (s *Set) Names() []Name {
	out := make([]Name, len(s.profiles))
	for i, p := range s.profiles {
		out[i] = p.Name
	}
	return out
}

// Lookup returns the profile registered under name, and whether one was. It
// is the fail-closed hook composition is built on: a miss is never served.
//
// Like All, it returns a deep clone (cloneProfileFields): a caller mutating
// the returned Profile's Handlers, Routes or any other reference-typed field
// must not be able to reach what the Set itself holds.
func (s *Set) Lookup(name Name) (Profile, bool) {
	p, ok := s.byName[name]
	if !ok {
		return Profile{}, false
	}
	return cloneProfileFields(p), true
}

// namespacedFaultKey is the one rule both sides of the fault engine's
// contract compute identically (Phase 10 unit 8): (*Set).Routes, which is
// what newSetFaultEngine registers a plan and a counter under, and
// Profile.Handler (by way of namespacedRoutes, below), which is what a
// request's own x.Route.FaultKey — and so its cursor and fault key — are
// built from. The two MUST agree on the same string for the same (name,
// kind, key), or an instanced listener's requests resolve no plan at all
// (fault.unknown_key) despite NewSet having accepted the registration.
//
// key is returned verbatim when kind is empty or equals name's own string
// form — every profile whose Kind is "" or equals Name, which is every
// profile registered before Kind existed and all four reference profiles
// today — so a route's FaultKey, and every cursor/fault key built from it,
// stays byte-for-byte what it already was. An empty key is also returned
// verbatim (there is nothing to namespace, and Validate already refuses an
// empty FaultKey on a real route — this only guards a synthetic Route such
// as NewMux's 404/405 catch-alls, which carry no FaultKey at all).
//
// When kind != string(name) — this listener instances a shared Kind under a
// Name of its own (docs/proposals/framework-seam.md, "Kind": "openai" /
// "openai_fallback") — key is namespaced by name, the LISTENER's own
// identity, not by the Kind the two instances have in common: that is what
// gives each instance an independent fault-engine counter and an
// independent fault plan instead of both aliasing the one Route.FaultKey
// their shared Profile() declares.
func namespacedFaultKey(name Name, kind, key string) string {
	if key == "" || kind == "" || kind == string(name) {
		return key
	}
	return string(name) + ":" + key
}

// namespacedRoutes returns p.Routes with each Route's FaultKey namespaced
// for instancing by namespacedFaultKey, and — for an instanced profile —
// each Route's Fault wrapped by instanceFault so the instance's own
// scenario block gets first say over its own plan. Both are no-op copies
// for every profile whose Kind is "" or equals its own Name (every profile
// registered before Kind existed, and all four reference profiles today).
//
// It is the ONE place this transformation is written, called from both
// composition points that must agree on the result: (*Set).Routes, which is
// what the fault engine's plans and counters are registered from, and
// Profile.Handler, which is what builds the mux a request is actually
// routed through (NewMux's MuxSpec.Routes become each request's x.Route).
// Because Profile.Handler applies it too, x.Route.FaultKey already IS the
// namespaced key by the time a request reaches resolveLane (lane.go) —
// Handle itself needs no awareness of Kind at all, and turnLaneKey's
// existing "produce Route.FaultKey verbatim" default keeps meaning exactly
// that, for whichever value FaultKey carries.
func namespacedRoutes(p Profile) []Route {
	kind := p.effectiveKind()
	instanced := kind != "" && kind != string(p.Name)
	out := make([]Route, len(p.Routes))
	for i, rt := range p.Routes {
		rt.FaultKey = namespacedFaultKey(p.Name, kind, rt.FaultKey)
		if instanced {
			rt.Fault = instanceFault(p.Name, rt.Fault)
		}
		out[i] = rt
	}
	return out
}

// instanceFault wraps a route's Fault closure so an instanced listener's own
// scenario block — addressed by its own Name, exactly how Exchange.EntryFor
// already resolves that block's ordinary turn content — gets first say over
// the plan its routes draw attempts from. base is what the Kind's own
// package authored (typically `func(s *scenario.Scenario) *scenario.Fault {
// return provider.TurnFault(s, "<kind>") }`, fixed at Route declaration and
// therefore blind to which listener Name is asking); it runs only when the
// instance's own block declares no fault of its own, which is what keeps a
// scenario that scripts only the Kind's primary block ("openai": 429)
// working unchanged for an instance that scripts nothing ("openai_fallback"
// falls back to that same plan). Without this, "a scenario block is
// addressed by Name" would hold for every dimension except the one the
// failover shape instancing exists for (D-1's "openai" / "openai_fallback"
// motivating example): the fallback could never script an outcome
// independent of the Kind's shared block.
func instanceFault(name Name, base func(*scenario.Scenario) *scenario.Fault) func(*scenario.Scenario) *scenario.Fault {
	return func(sc *scenario.Scenario) *scenario.Fault {
		if f := TurnFault(sc, string(name)); f != nil {
			return f
		}
		if base == nil {
			return nil
		}
		return base(sc)
	}
}

// Routes returns every route of every registered profile, in registration
// order — what a fault engine must be built from so that no registered
// route is fault-blind. An instanced profile's routes (Kind != Name) carry
// their FaultKey namespaced by namespacedRoutes, so two instances of one
// Kind register two independent plans and counters rather than aliasing
// the one FaultKey their shared Profile() declares; every other profile's
// FaultKey values are unchanged.
func (s *Set) Routes() []Route {
	var out []Route
	for _, p := range s.profiles {
		out = append(out, namespacedRoutes(p)...)
	}
	return out
}

// Validators returns the merged, entry-kind-keyed validator map of the named
// profiles, or of every registered profile when only is empty. Two profiles
// that share one Kind may safely contribute the same key (NewSet already
// proved they agree); Validators does not need to re-check that here.
//
// The validator of an entry kind a profile names in [Profile.Cancellable],
// [Profile.Backgroundable], [Profile.BackgroundCancellable] or
// [Profile.Stateful] is returned marked as such, which is how those opt-ins reach [ValidateScenario]. A map
// built by hand from Profile.Validators carries no mark, so ValidateScenario
// rejects every `cancel:`, `background:` and `state:` block in it. The mark wraps the profile's
// validator, so a type assertion on a marked value for an optional interface
// such as [RouteLister] fails; only ValidateScenario sees through the mark.
// Assert on the profile's own Validators instead.
func (s *Set) Validators(only ...Name) map[string]Validator {
	profiles := s.profiles
	if len(only) > 0 {
		profiles = make([]Profile, 0, len(only))
		for _, name := range only {
			if p, ok := s.byName[name]; ok {
				profiles = append(profiles, p)
			}
		}
	}
	out := make(map[string]Validator)
	cancelIn := make(map[string]bool)
	backgroundIn := make(map[string]bool)
	backgroundCancelIn := make(map[string]bool)
	for _, p := range profiles {
		maps.Copy(out, p.entryValidators())
		for _, kind := range p.Cancellable {
			cancelIn[kind] = true
		}
		for _, kind := range p.Backgroundable {
			backgroundIn[kind] = true
		}
		for _, kind := range p.BackgroundCancellable {
			backgroundCancelIn[kind] = true
		}
	}
	for kind := range cancelIn {
		out[kind] = cancellable{out[kind]}
	}
	for kind := range backgroundIn {
		out[kind] = backgroundable{out[kind]}
	}
	for kind := range backgroundCancelIn {
		out[kind] = backgroundCancellable{out[kind]}
	}
	// Outermost, so unmarkStateful needs to look only once.
	for _, p := range profiles {
		for kind, seed := range p.Stateful {
			if _, marked := out[kind].(stateful); !marked {
				out[kind] = stateful{out[kind], seed}
			}
		}
	}
	return out
}

// stateful marks the validator of an entry kind its profile names in
// [Profile.Stateful], carrying the seed function ValidateScenario runs at load.
type stateful struct {
	Validator
	seed func(*scenario.ProviderEntry, *Records) error
}

// cancellable marks the validator of an entry kind its profile names in
// [Profile.Cancellable]. ValidateScenario takes a plain validator map, so the
// mark is how the opt-in travels from a Set to it; ValidateScenario unwraps it
// before using the validator, so a RouteLister underneath is still found.
type cancellable struct{ Validator }

// backgroundable marks the validator of an entry kind its profile names in
// [Profile.Backgroundable], the way cancellable marks a cancel opt-in. One kind
// may carry several marks; ValidateScenario unwraps them in any nesting order.
type backgroundable struct{ Validator }

// backgroundCancellable marks the validator of an entry kind its profile names
// in [Profile.BackgroundCancellable], the way backgroundable marks a
// background opt-in.
type backgroundCancellable struct{ Validator }

// EntryKinds returns every scenario entry kind any registered profile
// declares a validator for, sorted. Sorted, not registration order: the
// source is a union of maps, which carries no registration order of its own
// to preserve, and a readiness message that reshuffled between runs would be
// miserable to diff (the same reasoning ValidateScenario's own findings
// ordering already follows).
func (s *Set) EntryKinds() []string {
	seen := make(map[string]struct{})
	for _, p := range s.profiles {
		for k := range p.entryValidators() {
			seen[k] = struct{}{}
		}
	}
	return slices.Sorted(maps.Keys(seen))
}

// DerivedIDs returns the union of every registered profile's DerivedIDs and
// StreamDerivedIDs, in registration order.
func (s *Set) DerivedIDs() (paths, streamPaths []string) {
	for _, p := range s.profiles {
		paths = append(paths, p.DerivedIDs...)
		streamPaths = append(streamPaths, p.StreamDerivedIDs...)
	}
	return paths, streamPaths
}

// LiveHosts returns the union of every registered profile's Hosts, in
// registration order.
func (s *Set) LiveHosts() []string {
	var out []string
	for _, p := range s.profiles {
		out = append(out, p.Hosts...)
	}
	return out
}

// CredentialNames returns the union of every registered profile's
// CredentialNames, in registration order — what composition merges into the
// journal's redaction vocabulary (house rule 4). internal/server and testkit
// pass this to Deps.CredentialNames and to the Ring's own
// Limits.CredentialNames, so a header or JSON property under any registered
// profile's vendor-declared name is masked at both redaction points, without
// internal/redact ever being exported or its own tables touched.
func (s *Set) CredentialNames() []string {
	var out []string
	for _, p := range s.profiles {
		out = append(out, p.CredentialNames...)
	}
	return out
}

// Faults builds a fault engine over sc, pre-registered against every route
// in the Set — not just the routes of whichever listeners a consumer happens
// to have enabled. It is the ONLY exported fault-engine constructor: the
// engine's own constructor (newSetFaultEngine, in fault_engine.go) stays
// unexported to the package, because a caller that could build an engine
// from its own route slice could build one that does not know an
// out-of-tree profile's route, and that engine would silently serve a clean
// 200 where the scenario scripted a 429 (the quietest failure class this
// framework has).
func (s *Set) Faults(sc *scenario.Scenario, opts ...FaultOption) Faults {
	return newSetFaultEngine(sc, s.Routes(), opts...)
}
