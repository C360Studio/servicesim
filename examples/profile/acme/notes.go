package acme

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/c360studio/servicesim/provider"
	"github.com/c360studio/servicesim/scenario"
)

// The notes resource: what a client writes here, it reads back. Nothing in the
// scenario scripts the result.
const (
	PatternNoteCreate = "POST /v1/notes"
	PatternNoteList   = "GET /v1/notes"
	PatternNoteUpdate = "PUT /v1/notes/{id}"

	FaultKeyNoteCreate = "acme:notes.create"
	FaultKeyNoteList   = "acme:notes.list"
	FaultKeyNoteUpdate = "acme:notes.update"

	// CodeNoteTextMissing reports an absent, non-string or empty text.
	CodeNoteTextMissing = "acme.note.text_missing"

	// CodeNoteUnknown reports an update of a note that does not exist.
	CodeNoteUnknown = "acme.note.unknown"
)

// notes is the one collection this profile keeps.
const notes = "notes"

var errNoteUnknown = errors.New("no such note")

// Note is the wire shape of one note, and the shape it is stored in.
type Note struct {
	ID   string `json:"id" yaml:"id"`
	Text string `json:"text" yaml:"text"`
}

// NoteList is GET /v1/notes's wire shape.
type NoteList struct {
	Notes []json.RawMessage `json:"notes"`
}

func noteRoutes() []provider.Route {
	route := func(pattern, key string) provider.Route {
		return provider.Route{
			Pattern: pattern, FaultKey: key, Credentials: defaultPlacements,
			Fault: func(s *scenario.Scenario) *scenario.Fault { return provider.TurnFault(s, string(Name)) },
		}
	}
	return []provider.Route{
		route(PatternNoteCreate, FaultKeyNoteCreate),
		route(PatternNoteList, FaultKeyNoteList),
		route(PatternNoteUpdate, FaultKeyNoteUpdate),
	}
}

// seedNotes is the entry's Profile.Stateful function: it turns the scenario's
// state: block into the notes every namespace starts with. Its error is a load
// error, so a bad block stops the process instead of surprising a request.
func seedNotes(e *scenario.ProviderEntry, r *provider.Records) error {
	var state struct {
		Notes []Note `yaml:"notes"`
	}
	if err := scenario.DecodeStrict(e.State, &state); err != nil {
		return err
	}
	for _, n := range state.Notes {
		if n.ID == "" || n.Text == "" {
			return errors.New("every note needs an id and a text")
		}
		if _, dup := r.Get(notes, n.ID); dup {
			return errors.New("two notes share the id " + n.ID)
		}
		if _, err := putNote(r, n); err != nil {
			return err
		}
	}
	return nil
}

// putNote stores a note as the bytes that will be served, and returns them.
func putNote(r *provider.Records, n Note) (json.RawMessage, error) {
	body, err := provider.Render(n, nil, nil)
	if err != nil {
		return nil, err
	}
	r.Put(notes, n.ID, body)
	return body, nil
}

// handleNoteCreate validates first, as every handler here does, and then writes
// in one transaction. If the scenario's fault loses this request, the write is
// dropped and the fault replaces the response; the handler does not look.
func handleNoteCreate(x *provider.Exchange) provider.Response {
	text := checkNote(x)
	if x.Failed() {
		return errorResponse(x)
	}
	var body []byte
	err := x.Records(func(r *provider.Records) (err error) {
		body, err = putNote(r, Note{ID: r.NextID(""), Text: text})
		return err
	})
	return noteResponse(x, "create", body, err)
}

func handleNoteUpdate(x *provider.Exchange) provider.Response {
	text := checkNote(x)
	if x.Failed() {
		return errorResponse(x)
	}
	id := x.Request.PathValue("id")
	var body []byte
	err := x.Records(func(r *provider.Records) (err error) {
		if _, ok := r.Get(notes, id); !ok {
			return errNoteUnknown
		}
		body, err = putNote(r, Note{ID: id, Text: text})
		return err
	})
	return noteResponse(x, "update", body, err)
}

func handleNoteList(x *provider.Exchange) provider.Response {
	checkAuth(x)
	if x.Failed() {
		return errorResponse(x)
	}
	list := NoteList{Notes: []json.RawMessage{}}
	err := x.Records(func(r *provider.Records) error {
		for _, rec := range r.List(notes) {
			list.Notes = append(list.Notes, rec.Value)
		}
		return nil
	})
	if err != nil {
		return noteResponse(x, "list", nil, err)
	}
	body, err := provider.Render(list, nil, nil)
	return noteResponse(x, "list", body, err)
}

// checkNote runs every check that needs no state and returns the text.
func checkNote(x *provider.Exchange) string {
	if !x.HasJSONContentType() {
		x.Warn(CodeContentType, "", "Content-Type %q is not a JSON media type", x.Request.Header.Get("Content-Type"))
	}
	checkAuth(x)
	text, ok := x.String("text")
	if !ok || strings.TrimSpace(text) == "" {
		x.Fail(CodeNoteTextMissing, "text", "text is required and must be a non-empty string")
	}
	return text
}

// noteResponse maps a transaction's outcome to Acme's answer. Records has
// already journaled its own failures; an unknown note is this vendor's to name.
func noteResponse(x *provider.Exchange, op string, body []byte, err error) provider.Response {
	switch {
	case errors.Is(err, errNoteUnknown):
		x.Fail(CodeNoteUnknown, "id", "no note has this id")
	case err != nil && !x.Failed():
		x.Fail(CodeProjectionInvalid, "", "storing or rendering a note failed")
	}
	if x.Failed() {
		return errorResponse(x)
	}
	return provider.Response{
		Status:        http.StatusOK,
		Body:          body,
		Label:         string(Name) + ".notes." + op + ".ok",
		FaultEligible: true,
		FaultBody:     faultBody,
	}
}
