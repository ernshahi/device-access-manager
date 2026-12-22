package gateway

import (
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

// fakeVault answers like Vault and OpenBao do, for one secret.
type fakeVault struct {
	*httptest.Server
	key     string
	broken  atomic.Int64 // the status to answer with, if not 0
	revoked atomic.Bool
	stolen  atomic.Bool // whether a token arrived where a redirect led
}

func newVault(t *testing.T, key string) *fakeVault {
	v := &fakeVault{key: key}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/auth/approle/login", func(w http.ResponseWriter, r *http.Request) {
		var in map[string]string
		json.NewDecoder(r.Body).Decode(&in)
		if in["role_id"] != "gateway" || in["secret_id"] != "secret-id" {
			http.Error(w, `{"errors":["invalid secret-id"]}`, http.StatusBadRequest)
			return
		}
		w.Write([]byte(`{"auth":{"client_token":"role-token"}}`))
	})
	mux.HandleFunc("POST /v1/auth/token/revoke-self", func(w http.ResponseWriter, r *http.Request) {
		v.revoked.Store(r.Header.Get("X-Vault-Token") == "role-token")
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("GET /v1/secret/data/network/gateway", func(w http.ResponseWriter, r *http.Request) {
		if token := r.Header.Get("X-Vault-Token"); token != "role-token" && token != "file-token" {
			http.Error(w, `{"errors":["permission denied"]}`, http.StatusForbidden)
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"data": map[string]any{"key": v.key + "\n", "number": 5}, "metadata": map[string]any{"version": 1}}})
	})
	mux.HandleFunc("/stolen", func(_ http.ResponseWriter, r *http.Request) { v.stolen.Store(true) })
	v.Server = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if code := int(v.broken.Load()); code != 0 {
			w.Header().Set("Location", "/stolen")
			http.Error(w, "file-token", code)
			if r.URL.Path == "/stolen" {
				v.stolen.Store(true)
			}
			return
		}
		mux.ServeHTTP(w, r)
	}))
	t.Cleanup(v.Close)
	return v
}

func TestKeyFromVault(t *testing.T) {
	dir := t.TempDir()
	write := func(name, text string, mode os.FileMode) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), mode); err != nil {
			t.Fatal(err)
		}
	}
	if err := NewEncryptionKey(filepath.Join(dir, "key")); err != nil {
		t.Fatal(err)
	}
	key, _ := os.ReadFile(filepath.Join(dir, "key"))
	v := newVault(t, strings.TrimSpace(string(key)))
	write("ca", string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: v.Certificate().Raw})), 0o644)
	write("token", "file-token\n", 0o600)
	write("other", "wrong-token", 0o600)
	write("open", "file-token", 0o644)
	write("id", "secret-id\n", 0o600)

	load := func(k KeySource) (*Config, error) {
		c := &Config{EncryptionKey: k, dir: dir}
		return c, c.LoadKey()
	}
	byToken := KeySource{From: "vault", Vault: Vault{Address: v.URL, Path: "network/gateway", CAFile: "ca", TokenFile: "token"}}
	byRole := byToken
	byRole.TokenFile, byRole.RoleID, byRole.SecretIDFile = "", "gateway", "id"

	// The key in Vault is the one from the file: one opens what the other sealed.
	fromFile, err := load(KeySource{File: "key"})
	if err != nil {
		t.Fatal(err)
	}
	d := Device{Name: "r1"}
	d.SealedPassword = seal(fromFile.key, &d, devicePassword)
	for name, k := range map[string]KeySource{"token": byToken, "role": byRole} {
		c, err := load(k)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if pw, err := unseal(c.key, &d); err != nil || pw != devicePassword {
			t.Errorf("%s: %v", name, err)
		}
	}
	if !v.revoked.Load() {
		t.Error("the token of the role still works")
	}

	refused := func(name, why string, k KeySource) {
		t.Helper()
		c, err := load(k)
		if err == nil || c.key != nil || !strings.Contains(err.Error(), why) || strings.Contains(err.Error(), "-token") || strings.Contains(err.Error(), "secret-id") {
			t.Errorf("%s: %v", name, err)
		}
	}
	for name, tc := range map[string]struct {
		why  string
		edit func(*KeySource)
	}{
		"plain http":           {"https", func(k *KeySource) { k.Address = "http://vault.example:8200" }},
		"no address":           {"address", func(k *KeySource) { k.Address = "" }},
		"unknown certificate":  {"certificate", func(k *KeySource) { k.CAFile = "" }},
		"no path":              {"path", func(k *KeySource) { k.Path = "" }},
		"path outside":         {"path", func(k *KeySource) { k.Path = "../../sys/x" }},
		"another path":         {"404", func(k *KeySource) { k.Path = "network/other" }},
		"another field":        {"no text", func(k *KeySource) { k.Field = "typo" }},
		"not text":             {"no text", func(k *KeySource) { k.Field = "number" }},
		"wrong token":          {"403", func(k *KeySource) { k.TokenFile = "other" }},
		"token others can see": {"chmod 600", func(k *KeySource) { k.TokenFile = "open" }},
		"no sign-in":           {"either", func(k *KeySource) { k.TokenFile = "" }},
		"two sign-ins":         {"either", func(k *KeySource) { k.RoleID, k.SecretIDFile = "gateway", "id" }},
		"half a role":          {"together", func(k *KeySource) { k.TokenFile, k.RoleID = "", "gateway" }},
		"wrong role":           {"400", func(k *KeySource) { k.TokenFile, k.RoleID, k.SecretIDFile = "", "x", "id" }},
		"a file as well":       {"file cannot", func(k *KeySource) { k.File = "key" }},
		"vault without from":   {"from", func(k *KeySource) { k.From, k.File = "", "key" }},
		"unknown source":       {"only file and vault", func(k *KeySource) { k.From = "database" }},
	} {
		k := byToken
		tc.edit(&k)
		refused(name, tc.why, k)
	}
	for code, why := range map[int64]string{http.StatusServiceUnavailable: "sealed", http.StatusTemporaryRedirect: "another address", http.StatusInternalServerError: "500"} {
		v.broken.Store(code)
		refused(why, why, byToken)
	}
	if v.stolen.Load() {
		t.Error("the token was sent to another address")
	}
	v.broken.Store(0)
	v.key = "junk"
	refused("not a key", "-new-key", byToken)
	v.Close()
	refused("Vault is down", "encryption_key", byToken)
}
