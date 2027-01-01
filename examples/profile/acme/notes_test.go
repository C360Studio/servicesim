package acme_test

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"example.test/acmesim/acme"

	"github.com/c360studio/servicesim/contracts"
	"github.com/c360studio/servicesim/testkit"
)

// notesScenarioYAML declares one starting note and nothing else: no turn says
// what a list answers after a write.
const notesScenarioYAML = `
version: 1
name: acme-notes
providers:
  acme:
    state:
      notes:
        - {id: "1", text: first}
`

// send issues one authenticated request and returns its status and body; a
// status of 0 means no usable reply arrived.
func send(t *testing.T, client *http.Client, method, url, body string) (int, string) {
	t.Helper()
	req, err := http.NewRequest(method, url, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(authed(t, req))
	if err != nil {
		return 0, ""
	}
	defer func() { _ = resp.Body.Close() }()
	got, err := io.ReadAll(resp.Body)
	if err != nil {
		return 0, ""
	}
	return resp.StatusCode, string(got)
}

// spec: entity-state / Read after write
// spec: entity-state / Deterministic records
// spec: entity-state / Atomic writes under faults
func TestAcmeNotesReadAfterWrite(t *testing.T) {
	steps := []struct {
		method, path, body string
		status             int
		golden             string
	}{
		{"POST", "/v1/notes", `{"text":"second & new"}`, 200, "acme-note-create.json"},
		{"PUT", "/v1/notes/1", `{"text":"first, edited"}`, 200, "acme-note-update.json"},
		{"PUT", "/v1/notes/9", `{"text":"nowhere"}`, 404, ""},
		{"PUT", "/v1/notes/1", `{}`, 400, ""},
		{"GET", "/v1/notes", ``, 200, "acme-notes-list.json"},
	}
	sim := testkit.Start(t, testkit.WithProfiles(acme.Profile()), testkit.WithScenarioYAML(notesScenarioYAML))

	// Two namespaces run one sequence: the same bytes, and neither sees the other.
	var runs [2][]string
	for i, name := range []string{"one", "two"} {
		ns := sim.Namespace(t, name)
		for _, s := range steps {
			status, body := send(t, ns.Client(), s.method, ns.URL(acme.Name)+s.path, s.body)
			if status != s.status {
				t.Fatalf("%s %s = %d %s, want %d", s.method, s.path, status, body, s.status)
			}
			if s.golden != "" {
				golden, err := contracts.Read(acme.Profile().Contracts, s.golden)
				if err != nil {
					t.Fatal(err)
				}
				if want := strings.TrimSpace(string(golden)); body != want {
					t.Errorf("%s %s\n got %s\nwant %s", s.method, s.path, body, want)
				}
			}
			runs[i] = append(runs[i], body)
		}
	}
	for i := range steps {
		if runs[0][i] != runs[1][i] {
			t.Errorf("step %d differs between namespaces:\n%s\n%s", i, runs[0][i], runs[1][i])
		}
	}

	sim.Reset()
	if _, body := send(t, sim.Client(), "GET", sim.Namespace(t, "one").URL(acme.Name)+"/v1/notes", ""); body != `{"notes":[{"id":"1","text":"first"}]}` {
		t.Errorf("after a reset the namespace should hold its starting notes, got %s", body)
	}
}

// A lost request and a lost reply look alike to the client and differ in state.
//
// spec: entity-state / Atomic writes under faults
func TestAcmeNotesUnderFaults(t *testing.T) {
	const faulted = notesScenarioYAML + `    fault:
      attempts:
        - {kind: close_before_headers}
        - {kind: close_before_headers, accepted: true}
        - {status: 429}
`
	sim := testkit.Start(t, testkit.WithProfiles(acme.Profile()), testkit.WithScenarioYAML(faulted))
	url := sim.URL(acme.Name) + "/v1/notes"
	for i, want := range []int{0, 0, 429, 200} {
		if status, body := send(t, sim.Client(), "POST", url, `{"text":"n"}`); status != want {
			t.Fatalf("create %d = %d %s, want %d", i, status, body, want)
		}
	}
	// The list route has its own cursor into the same plan: spend its attempts.
	for range 3 {
		send(t, sim.Client(), "GET", url, "")
	}
	_, body := send(t, sim.Client(), "GET", url, "")
	// 2 is the accepted create, 3 the unfaulted one. The other two left nothing.
	const want = `{"notes":[{"id":"1","text":"first"},{"id":"2","text":"n"},{"id":"3","text":"n"}]}`
	if body != want {
		t.Errorf("notes after the faults\n got %s\nwant %s", body, want)
	}
}
