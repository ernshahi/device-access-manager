package dashboard

import (
	"net/http"
	"strings"
	"testing"

	"device-access-manager/internal/gateway"
	"device-access-manager/internal/store"
	"device-access-manager/internal/storetest"
)

const publicKey = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOMqqnkVzrm0SdG6UOoqKLsabgH5C9okWi0dh2l9GKJl nils@laptop"

func TestNewPersonChoosesTheirPassword(t *testing.T) {
	t.Parallel()
	s := newServer(t)
	ada := as(s, "ada")
	add := map[string]any{"name": " nils ", "roles": []string{"engineer"}, "teams": []string{"North"}, "authorized_key": publicKey, "password": true}
	first := decode[map[string]string](t, do(s, "POST", "/api/admin/people", add, ada))["password"]
	if len(first) < 20 {
		t.Fatalf("password of %d characters", len(first))
	}
	expect(t, "same name again", do(s, "POST", "/api/admin/people", add, ada), http.StatusConflict)

	w := login(s, "nils", first)
	expect(t, "first sign-in", w, http.StatusNoContent)
	nils := with(w.Result().Cookies()[0])
	if m := decode[map[string]any](t, do(s, "GET", "/api/me", nil, nils)); m["must_change"] != true {
		t.Errorf("got %v", m)
	}
	expect(t, "before choosing a password", do(s, "GET", "/api/devices", nil, nils), http.StatusForbidden)

	mine := "my own long password"
	choose := func(current, pw string) int {
		return do(s, "POST", "/api/password", map[string]string{"current": current, "new": pw}, nils).Code
	}
	for name, v := range map[string][2]string{
		"short": {first, "short"}, "the same": {first, first}, "too long": {first, strings.Repeat("é", 37)}, "wrong current": {"wrong", mine},
	} {
		if c := choose(v[0], v[1]); c != http.StatusBadRequest {
			t.Errorf("%s: %d", name, c)
		}
	}
	if c := choose(first, mine); c != http.StatusNoContent {
		t.Fatalf("choose: %d", c)
	}
	expect(t, "the old cookie", do(s, "GET", "/api/me", nil, nils), http.StatusUnauthorized)
	expect(t, "the first password", login(s, "nils", first), http.StatusUnauthorized)
	w = login(s, "nils", mine)
	expect(t, "their own password", w, http.StatusNoContent)
	expect(t, "afterwards", do(s, "GET", "/api/devices", nil, with(w.Result().Cookies()[0])), http.StatusOK)

	for _, c := range decode[items[store.Change]](t, do(s, "GET", "/api/admin/changes", nil, ada)).Items {
		for _, f := range c.Fields {
			if strings.Contains(f.To, first) || strings.Contains(f.To, "$2a$") {
				t.Error("a password is in the record")
			}
		}
	}
	if w := do(s, "GET", "/api/admin/people", nil, ada); strings.Contains(w.Body.String(), "$2a$") {
		t.Error("the page is told password hashes")
	}
}

func TestGivenPasswordExpires(t *testing.T) {
	t.Parallel()
	s := newServer(t)
	pw := decode[map[string]string](t, do(s, "POST", "/api/admin/people/alice/password", nil, as(s, "ada")))["password"]
	expect(t, "the password before the reset", login(s, "alice", password), http.StatusUnauthorized)
	storetest.Exec(t, databaseURL(t, s), `UPDATE users SET password_expires_at = now() WHERE name = 'alice'`)
	if err := s.dir.Refresh(t.Context(), s.db); err != nil {
		t.Fatal(err)
	}
	w := login(s, "alice", pw)
	expect(t, "after it expired", w, http.StatusForbidden)
	if len(w.Result().Cookies()) != 0 {
		t.Error("got a cookie")
	}
}

func TestChangesCountAtOnce(t *testing.T) {
	t.Parallel()
	s := newServer(t)
	ada, alice, paul := as(s, "ada"), as(s, "alice"), as(s, "paul")
	expect(t, "as an engineer", do(s, "GET", "/api/devices", nil, alice), http.StatusOK)
	alices := map[string]any{"roles": []string{"engineer"}, "teams": []string{"North"}}
	expect(t, "new role", do(s, "POST", "/api/admin/people/alice", map[string]any{"roles": []string{"operator"}, "teams": []string{}, "before": alices}, ada), http.StatusNoContent)
	expect(t, "as an operator", do(s, "GET", "/api/sessions", nil, alice), http.StatusOK)
	expect(t, "no longer an engineer", do(s, "GET", "/api/devices", nil, alice), http.StatusForbidden)

	expect(t, "turn off", do(s, "POST", "/api/admin/people/paul/turn-off", nil, ada), http.StatusNoContent)
	expect(t, "turned off", do(s, "GET", "/api/me", nil, paul), http.StatusUnauthorized)
	expect(t, "sign in", login(s, "paul", password), http.StatusUnauthorized)
	if d := decode[map[string]any](t, do(s, "GET", "/api/people/paul", nil, alice)); d["turned_off"] != true {
		t.Errorf("got %v", d)
	}
	expect(t, "turn on", do(s, "POST", "/api/admin/people/paul/turn-on", nil, ada), http.StatusNoContent)
	expect(t, "the old cookie", do(s, "GET", "/api/me", nil, paul), http.StatusUnauthorized)
	expect(t, "themselves", do(s, "POST", "/api/admin/people/ada/turn-off", nil, ada), http.StatusForbidden)
	expect(t, "own roles", do(s, "POST", "/api/admin/people/ada", map[string]any{"roles": []string{"admin", "approver"}, "before": map[string]any{"roles": []string{"admin"}}}, ada), http.StatusForbidden)

	expect(t, "add a team", do(s, "POST", "/api/admin/teams", teamForm{Name: " West "}, ada), http.StatusNoContent)
	expect(t, "change it", do(s, "POST", "/api/admin/teams/change", teamForm{Name: "West", NewName: "Far west", AllDevices: true}, ada), http.StatusNoContent)
	expect(t, "remove it", do(s, "POST", "/api/admin/teams/remove", teamForm{Name: "Far west"}, ada), http.StatusNoContent)
	expect(t, "remove it again", do(s, "POST", "/api/admin/teams/remove", teamForm{Name: "Far west"}, ada), http.StatusConflict)
	if !s.dir.HasRole("paul", gateway.RoleApprover) {
		t.Error("paul came back without the role")
	}
}

func TestBadPeopleAreRefused(t *testing.T) {
	t.Parallel()
	s := newServer(t)
	ada := as(s, "ada")
	for name, body := range map[string]map[string]any{
		"path":        {"name": "../x"},
		"no name":     {"name": ""},
		"device name": {"name": "a@router1"},
		"role":        {"name": "nils", "roles": []string{"boss"}},
		"private key": {"name": "nils", "authorized_key": "-----BEGIN OPENSSH PRIVATE KEY-----"},
		"two keys":    {"name": "nils", "authorized_key": publicKey + "\n" + publicKey},
		"key options": {"name": "nils", "authorized_key": `command="x" ` + publicKey},
	} {
		expect(t, name, do(s, "POST", "/api/admin/people", body, ada), http.StatusBadRequest)
	}
	for _, name := range []string{" ", strings.Repeat("x", 65), "a\nb"} {
		expect(t, "team "+name, do(s, "POST", "/api/admin/teams", teamForm{Name: name}, ada), http.StatusBadRequest)
	}
}

// The program can be restarted without anyone having to sign in again.
func TestSignInSurvivesARestart(t *testing.T) {
	t.Parallel()
	s := newServer(t)
	olivia := as(s, "olivia")
	again := New(s.cfg, s.dir, s.gw, s.db, s.log)
	expect(t, "after a restart", do(again, "GET", "/api/me", nil, olivia), http.StatusOK)
	storetest.Exec(t, databaseURL(t, s), `ALTER TABLE web_sessions RENAME TO gone`)
	expect(t, "without the database", do(again, "GET", "/api/me", nil, olivia), http.StatusInternalServerError)
}
