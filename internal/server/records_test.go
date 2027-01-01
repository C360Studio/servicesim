package server

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/c360studio/servicesim/internal/config"
	"github.com/c360studio/servicesim/provider"
	"github.com/c360studio/servicesim/scenario"
)

// vaultSet is one stateful profile that stores request bodies whole and lists
// them: the least a resource can be, and the most a record can leak.
func vaultSet(t *testing.T) *provider.Set {
	t.Helper()
	answer := func(x *provider.Exchange, fn func(*provider.Records) []byte) provider.Response {
		var body []byte
		if err := x.Records(func(r *provider.Records) error { body = fn(r); return nil }); err != nil {
			return provider.Response{Status: http.StatusInsufficientStorage, Body: []byte(`{"error":"full"}`), Label: "vault.full"}
		}
		return provider.Response{Status: http.StatusOK, Body: body, Label: "vault.ok", FaultEligible: true}
	}
	set, err := provider.NewSet(provider.Profile{
		Name: "vault", Title: "Vault", Summary: "a stateful fixture",
		Handlers: map[string]provider.Handler{
			"POST /items": func(x *provider.Exchange) provider.Response {
				return answer(x, func(r *provider.Records) []byte {
					id := r.NextID("")
					r.Put("items", id, x.Raw)
					return []byte(`{"id":"` + id + `"}`)
				})
			},
			"GET /items": func(x *provider.Exchange) provider.Response {
				return answer(x, func(r *provider.Records) []byte {
					items := []json.RawMessage{}
					for _, rec := range r.List("items") {
						items = append(items, rec.Value)
					}
					b, _ := json.Marshal(items)
					return b
				})
			},
		},
		Routes:      []provider.Route{{Pattern: "POST /items", FaultKey: "vault:create"}, {Pattern: "GET /items", FaultKey: "vault:list"}},
		ErrorBody:   func(provider.Refusal) []byte { return []byte(`{"error":"refused"}`) },
		DefaultAuth: scenario.AuthOptional,
		Stateful: map[string]func(*scenario.ProviderEntry, *provider.Records) error{
			"vault": func(e *scenario.ProviderEntry, r *provider.Records) error {
				var seed []string
				if err := e.State.Decode(&seed); err != nil {
					return err
				}
				for _, s := range seed {
					r.Put("items", "seed-"+s, json.RawMessage(`"`+s+`"`))
				}
				return nil
			},
		},
	})
	require.NoError(t, err)
	return set
}

func vaultConfig(t *testing.T, args ...string) config.Config {
	t.Helper()
	cfg, err := config.Load(vaultSet(t), append([]string{
		"--bind-address", "127.0.0.1", "--admin-port", "0", "--vault-port", "0", "--shutdown-grace", "10s",
	}, args...), nil)
	require.NoError(t, err)
	return cfg
}

func vaultScenario(name, state string) string {
	return "version: 1\nname: " + name + "\nproviders:\n  vault:\n    state: " + state + "\n"
}

// spec: entity-state / Bounded records
// spec: entity-state / Isolated records
func TestRecordBoundAndScopedReset(t *testing.T) {
	t.Parallel()
	h := start(t, vaultConfig(t, append(writeScenario(t, vaultScenario("v", "[a]")), "--max-records", "2")...), discard())
	vault, adm := h.Addr("vault"), h.Addr("admin")
	create := func(ns string) int {
		status, _ := postBody(t, vault, "/n/"+ns+"/items", `{"v":"x"}`)
		return status
	}
	list := func(ns string) string {
		_, body := get(t, vault, "/n/"+ns+"/items")
		return string(body)
	}

	assert.Equal(t, http.StatusOK, create("one"))
	assert.Equal(t, http.StatusOK, create("two"))
	assert.Equal(t, http.StatusInsufficientStorage, create("one"), "--max-records 2 is seed plus one")
	assert.Equal(t, `["a",{"v":"x"}]`, list("one"))

	require.Equal(t, http.StatusOK, resetScope(t, adm, "namespace=one"))
	assert.Equal(t, `["a"]`, list("one"), "back to the seed")
	assert.Equal(t, `["a",{"v":"x"}]`, list("two"), "untouched")
	require.Equal(t, http.StatusOK, resetScope(t, adm, "all=true"))
	assert.Equal(t, `["a"]`, list("two"))
}

// spec: entity-state / Isolated records
func TestScenariosInOneNamespaceKeepTheirOwnRecords(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	for name, state := range map[string]string{"left": "[l]", "right": "[r]"} {
		require.NoError(t, os.WriteFile(filepath.Join(dir, name+".yaml"), []byte(vaultScenario(name, state)), 0o600))
	}
	h := start(t, vaultConfig(t, "--scenario-dir", dir), discard())
	status, body := postBody(t, h.Addr("vault"), "/x/left/n/t/items", `{"v":"x"}`)
	require.Equal(t, http.StatusOK, status, body)

	_, left := get(t, h.Addr("vault"), "/x/left/n/t/items")
	_, right := get(t, h.Addr("vault"), "/x/right/n/t/items")
	assert.Equal(t, `["l",{"v":"x"}]`, string(left))
	assert.Equal(t, `["r"]`, string(right), "the other scenario starts from its own seed and sees no write")
}

// A request names its scenario by file name under /x/ and by nothing without it,
// while the YAML name: is free text. Neither spelling may decide which records a
// request sees: the scenario that was loaded does.
//
// spec: entity-state / Isolated records
func TestScenarioNamesDoNotDecideWhoseRecordsTheseAre(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	for file, src := range map[string]string{
		"default": vaultScenario("happy", "[d]"), // its name: is the other file's name
		"happy":   vaultScenario("happy", "[h]"),
	} {
		require.NoError(t, os.WriteFile(filepath.Join(dir, file+".yaml"), []byte(src), 0o600))
	}
	h := start(t, vaultConfig(t, "--scenario-dir", dir), discard())
	list := func(path string) string {
		_, body := get(t, h.Addr("vault"), path)
		return string(body)
	}
	status, body := postBody(t, h.Addr("vault"), "/n/t/items", `{"v":"x"}`)
	require.Equal(t, http.StatusOK, status, body)

	assert.Equal(t, `["h"]`, list("/x/happy/n/t/items"), "another scenario with an overlapping name")
	assert.Equal(t, `["d",{"v":"x"}]`, list("/n/t/items"))
	assert.Equal(t, `["d",{"v":"x"}]`, list("/x/default/n/t/items"), "the same scenario, asked for by file name")
}

// A record holds what the client sent, unmasked, because the client reads it
// back. Nothing else may show it.
//
// spec: entity-state / Private records
func TestAStoredCredentialIsServedOnlyByTheVendorRoute(t *testing.T) {
	t.Parallel()
	const key = "sk-live-9f3c1d7b2a4e6f80"
	logs := &logBuffer{}
	h := start(t, vaultConfig(t, append(writeScenario(t, vaultScenario("v", "[]")), "--max-records", "1")...), slog.New(slog.NewJSONHandler(logs, nil)))
	vault, adm := h.Addr("vault"), h.Addr("admin")

	status, _ := postBody(t, vault, "/items", `{"api_key":"`+key+`"}`)
	require.Equal(t, http.StatusOK, status)
	status, _ = postBody(t, vault, "/items", `{"api_key":"`+key+`"}`)
	require.Equal(t, http.StatusInsufficientStorage, status, "a refusal, whose finding must not quote the value")
	_, body := get(t, vault, "/items")
	require.Contains(t, string(body), key, "the read-back is exact; without this the rest proves nothing")

	for _, path := range []string{"/__admin/requests", "/__admin/jobs", "/__admin/namespaces", "/__admin/scenario"} {
		status, body := get(t, adm, path)
		require.Equal(t, http.StatusOK, status, path)
		assert.NotContains(t, string(body), key, path)
	}
	assert.NotContains(t, logs.String(), key)
}

// spec: entity-state / Declared starting state
func TestABadStartingStateStopsTheServer(t *testing.T) {
	t.Parallel()
	_, err := New(vaultConfig(t, writeScenario(t, vaultScenario("v", "{not: a list}"))...), discard())
	require.ErrorContains(t, err, "providers.vault.state")
}
