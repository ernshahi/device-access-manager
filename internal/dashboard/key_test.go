package dashboard

import (
	"crypto/rand"
	"crypto/rsa"
	"net/http"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"

	"device-access-manager/internal/gateway"
	"device-access-manager/internal/store"
	"device-access-manager/internal/storetest"
)

func TestChangeOwnKey(t *testing.T) {
	t.Parallel()
	s := newServer(t)
	change(s, func(d *store.Directory) {
		d.Users = append(d.Users, gateway.User{Name: "cora", Roles: []gateway.Role{gateway.RoleEngineer}, CompanyID: "c1"})
	})
	alice := as(s, "alice")
	save := func(who func(*http.Request), key, pw string) int {
		return do(s, "POST", "/api/my-key", map[string]string{"key": key, "password": pw}, who).Code
	}
	want := func(what string, got, code int) {
		t.Helper()
		if got != code {
			t.Errorf("%s: %d, want %d", what, got, code)
		}
	}
	now := func(who func(*http.Request)) string {
		return decode[map[string]string](t, do(s, "GET", "/api/my-key", nil, who))["fingerprint"]
	}
	r, err := rsa.GenerateKey(rand.Reader, 1024)
	if err != nil {
		t.Fatal(err)
	}
	weak, _ := ssh.NewPublicKey(r.Public())
	want("without the password", save(alice, publicKey, ""), http.StatusBadRequest)
	want("wrong password", save(alice, publicKey, "wrong"), http.StatusBadRequest)
	want("not a key", save(alice, "hello", password), http.StatusBadRequest)
	want("two keys", save(alice, publicKey+"\n"+publicKey, password), http.StatusBadRequest)
	want("key with a command", save(alice, `command="x" `+publicKey, password), http.StatusBadRequest)
	want("weak key", save(alice, string(ssh.MarshalAuthorizedKey(weak)), password), http.StatusBadRequest)
	if now(alice) != "" {
		t.Fatal("a refused key was saved")
	}
	want("save", save(alice, publicKey, password), http.StatusNoContent)
	if !strings.HasPrefix(now(alice), "SHA256:") || s.dir.KeyOf("eve") != "" {
		t.Errorf("got %q", now(alice))
	}
	c := decode[items[store.Change]](t, do(s, "GET", "/api/admin/changes?find=alice", nil, as(s, "ada"))).Items
	if len(c) != 1 || c[0].Action != "key_changed" || c[0].By != "alice" || c[0].Fields[0].To != now(alice) {
		t.Errorf("got %+v", c)
	}
	want("remove", save(alice, "", password), http.StatusNoContent)
	if now(alice) != "" {
		t.Error("the key is still there")
	}

	// Without a password, a recent sign-in counts instead.
	cora := with(&http.Cookie{Name: cookieName, Value: "cora"})
	if err := s.db.StartWebSession(t.Context(), "cora", "cora", store.Credential{CompanyID: "c1"}, signInLasts); err != nil {
		t.Fatal(err)
	}
	want("after a company sign-in", save(cora, publicKey, ""), http.StatusNoContent)
	storetest.Exec(t, databaseURL(t, s), `UPDATE web_sessions SET ends_at = ends_at - interval '11 minutes' WHERE username = 'cora'`)
	want("too long after it", save(cora, "", ""), http.StatusForbidden)

	// The password was reset while the old one was checked.
	proof := store.Proof{PasswordHash: "old"}
	if err := s.db.ChangeOwnKey(t.Context(), "alice", proof, publicKey, signInLasts); err != store.ErrPassword {
		t.Errorf("got %v", err)
	}
}
