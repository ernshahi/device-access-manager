package dashboard

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"device-access-manager/internal/gateway"
	"device-access-manager/internal/store"
	"device-access-manager/internal/storetest"
)

func TestMain(m *testing.M) { storetest.Main(m) }

const password = "a-password-for-tests"

// Hashing is slow on purpose, so it is done once.
var testHash = sync.OnceValues(func() (string, error) { return gateway.HashPassword(password) })

// fakeGateway has one open session, number 7.
type fakeGateway struct{ endedBy string }

func (*fakeGateway) Live() []store.Session {
	return []store.Session{{ID: 7, User: "alice", Device: "router1"}}
}

func (*fakeGateway) HistoryVersion() uint64 { return 3 }

// Connect repeats who asked for what, and then whatever is typed.
func (*fakeGateway) Connect(user, device, _ string, signIn store.SignIn, size gateway.Size, s gateway.Screen) {
	fmt.Fprintln(s, user, device, signIn == store.SignInOf(user), size.Cols, size.Rows)
	b := make([]byte, 100)
	n, _ := s.Read(b)
	s.Write(b[:n])
	select {
	case to := <-s.Resized:
		fmt.Fprintln(s, to.Cols, to.Rows)
	case <-s.Left:
	}
}

func (g *fakeGateway) End(id uint64, by string) bool {
	if id != 7 {
		return false
	}
	g.endedBy = by
	return true
}

// databases has the address of each server's database.
var databases sync.Map

func databaseURL(t *testing.T, s *Server) string {
	t.Helper()
	url, ok := databases.Load(s.db)
	if !ok {
		t.Fatal("no database")
	}
	return url.(string)
}

func newServer(t *testing.T) *Server {
	t.Helper()
	hash, err := testHash()
	if err != nil {
		t.Fatal(err)
	}
	user := func(name string, roles ...gateway.Role) gateway.User {
		return gateway.User{Name: name, Roles: roles, PasswordHash: hash}
	}
	people := store.Directory{
		Users: []gateway.User{
			user("alice", gateway.RoleEngineer), user("paul", gateway.RoleApprover), user("olivia", gateway.RoleOperator),
			user("eve", gateway.RoleEngineer, gateway.RoleApprover), user("newcomer"),
			user("ada", gateway.RoleAdmin), user("petra", gateway.RoleApprover), user("sam", gateway.RoleApprover),
			{Name: "carol", Roles: []gateway.Role{gateway.RoleOperator}}, // no password set
		},
		Devices: []gateway.Device{{Name: "router1", Vendor: "Cisco", Site: "north", Owner: "North", Address: "192.0.2.1:22", Username: "secret-account", SealedPassword: []byte{1}}},
		Teams: []gateway.Team{
			{Name: "North", Members: []string{"paul", "eve", "alice"}},
			{Name: "South", Members: []string{"petra"}},
			{Name: "Security", Members: []string{"sam"}, AllDevices: true},
		},
	}
	db, url := storetest.New(t)
	cfg := &gateway.Config{EncryptionKey: gateway.KeySource{File: filepath.Join(t.TempDir(), "key")}}
	if err := errors.Join(gateway.NewEncryptionKey(cfg.EncryptionKey.File), cfg.LoadKey()); err != nil {
		t.Fatal(err)
	}
	s := New(cfg, gateway.NewDirectory(store.Directory{}), &fakeGateway{}, db, slog.New(slog.NewTextHandler(io.Discard, nil)))
	databases.Store(s.db, url)
	save(s, people)
	return s
}

// change gives the server a changed directory.
func change(s *Server, f func(*store.Directory)) {
	d := s.dir.Contents()
	f(&d)
	save(s, d)
}

func save(s *Server, d store.Directory) {
	ctx := context.Background()
	if err := errors.Join(s.db.Import(ctx, d, true), s.dir.Refresh(ctx, s.db)); err != nil {
		panic(err)
	}
}

func setRoles(d *store.Directory, name string, roles ...gateway.Role) {
	for i := range d.Users {
		if d.Users[i].Name == name {
			d.Users[i].Roles = roles
		}
	}
}

func do(s *Server, method, path string, body any, change func(*http.Request)) *httptest.ResponseRecorder {
	b, _ := json.Marshal(body)
	r := httptest.NewRequest(method, path, bytes.NewReader(b))
	r.Host = "127.0.0.1:8222"
	r.Header.Set("Content-Type", "application/json")
	if change != nil {
		change(r)
	}
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, r)
	return w
}

func login(s *Server, name, pw string) *httptest.ResponseRecorder {
	return do(s, "POST", "/api/login", map[string]string{"user": name, "password": pw}, nil)
}

func with(c *http.Cookie) func(*http.Request) { return func(r *http.Request) { r.AddCookie(c) } }

// as signs someone in without the slow password check.
func as(s *Server, name string) func(*http.Request) {
	token := rand.Text()
	if err := s.db.StartWebSession(context.Background(), token, name, store.Credential{PasswordHash: s.dir.PasswordHash(name)}, time.Hour); err != nil {
		panic(err)
	}
	return with(&http.Cookie{Name: cookieName, Value: token})
}

func expect(t *testing.T, what string, w *httptest.ResponseRecorder, code int) {
	t.Helper()
	if w.Code != code {
		t.Errorf("%s: %d %s, want %d", what, w.Code, strings.TrimSpace(w.Body.String()), code)
	}
}

func decode[T any](t *testing.T, w *httptest.ResponseRecorder) (out T) {
	t.Helper()
	if w.Code != http.StatusOK {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestSignInAndOut(t *testing.T) {
	t.Parallel()
	s := newServer(t)
	w := login(s, "olivia", password)
	if w.Code != http.StatusNoContent || len(w.Result().Cookies()) != 1 {
		t.Fatalf("sign-in: %d", w.Code)
	}
	c := w.Result().Cookies()[0]
	if !c.HttpOnly || c.SameSite != http.SameSiteStrictMode {
		t.Errorf("cookie is not protected: %v", c)
	}
	if w := do(s, "GET", "/api/me", nil, with(c)); strings.TrimSpace(w.Body.String()) != `{"has_password":true,"must_change":false,"roles":["operator"],"user":"olivia"}` {
		t.Errorf("who is signed in: %s", w.Body)
	}
	expect(t, "sign-out", do(s, "POST", "/api/logout", nil, with(c)), http.StatusNoContent)
	expect(t, "after signing out", do(s, "GET", "/api/me", nil, with(c)), http.StatusUnauthorized)
}

func TestRefusedSignIns(t *testing.T) {
	t.Parallel()
	s := newServer(t)
	for _, tc := range []struct {
		name, pw string
		want     int
	}{
		{"newcomer", password, http.StatusForbidden}, // no role
		{"olivia", "wrong", http.StatusUnauthorized},
		{"carol", "", http.StatusUnauthorized},
		{"nobody", password, http.StatusUnauthorized},
	} {
		w := login(s, tc.name, tc.pw)
		expect(t, tc.name, w, tc.want)
		if len(w.Result().Cookies()) != 0 {
			t.Errorf("%s got a cookie", tc.name)
		}
	}
	expect(t, "made-up cookie", do(s, "GET", "/api/me", nil, with(&http.Cookie{Name: cookieName, Value: "guess"})), http.StatusUnauthorized)
}

func TestEachRoleCanOnlyDoItsPart(t *testing.T) {
	t.Parallel()
	s := newServer(t)
	people := []string{"alice", "paul", "olivia", "ada"} // engineer, approver, operator, administrator
	for _, tc := range []struct {
		method, path string
		allowed      string
	}{
		{"GET", "/api/me", "alice paul olivia ada"},
		{"POST", "/api/password", "alice paul olivia ada"},
		{"GET", "/api/devices", "alice"},
		{"GET", "/api/requests/mine", "alice"},
		{"POST", "/api/requests", "alice"},
		{"POST", "/api/requests/1/cancel", "alice"},
		{"GET", "/api/requests/pending", "paul"},
		{"POST", "/api/requests/1/approve", "paul"},
		{"POST", "/api/requests/1/deny", "paul"},
		{"GET", "/api/access/devices", "paul olivia"},
		{"POST", "/api/access/remove", "paul olivia"},
		{"GET", "/api/people/alice", "paul olivia"},
		{"GET", "/api/devices/router1", "paul olivia"},
		{"GET", "/api/sessions", "olivia"},
		{"GET", "/api/history", "olivia"},
		{"GET", "/api/recordings/x.cast", "olivia"},
		{"POST", "/api/sessions/8/end", "olivia"},
		{"GET", "/api/admin/people", "ada"},
		{"POST", "/api/admin/people", "ada"},
		{"POST", "/api/admin/people/nobody", "ada"},
		{"POST", "/api/admin/people/nobody/password", "ada"},
		{"POST", "/api/admin/people/nobody/turn-off", "ada"},
		{"POST", "/api/admin/people/nobody/turn-on", "ada"},
		{"GET", "/api/admin/teams", "ada"},
		{"POST", "/api/admin/teams", "ada"},
		{"POST", "/api/admin/teams/change", "ada"},
		{"POST", "/api/admin/teams/remove", "ada"},
		{"POST", "/api/admin/teams/set-admin", "ada"},
		{"GET", "/api/admin/teams/candidates", "ada"},
		{"POST", "/api/admin/teams/add-member", "ada"},
		{"POST", "/api/admin/teams/remove-member", "ada"},
		{"GET", "/api/my-key", "alice eve"},
		{"POST", "/api/my-key", "alice eve"},
		{"GET", "/api/admin/changes", "ada"},
		{"GET", "/api/admin/devices", "ada"},
		{"POST", "/api/admin/devices", "ada"},
		{"POST", "/api/admin/devices/nothing", "ada"},
		{"POST", "/api/admin/devices/nothing/turn-off", "ada"},
		{"POST", "/api/admin/devices/nothing/turn-on", "ada"},
		{"POST", importPath, "ada"},
	} {
		expect(t, tc.path+" signed out", do(s, tc.method, tc.path, nil, nil), http.StatusUnauthorized)
		for _, p := range people {
			code := do(s, tc.method, tc.path, map[string]string{"user": "alice", "device": "router1"}, as(s, p)).Code
			if allowed := strings.Contains(tc.allowed, p); allowed == (code == http.StatusForbidden) || code == http.StatusInternalServerError {
				t.Errorf("%s %s as %s: %d", tc.method, tc.path, p, code)
			}
		}
	}
}

func TestLosingTheRoleEndsAccess(t *testing.T) {
	t.Parallel()
	s := newServer(t)
	olivia := as(s, "olivia")
	expect(t, "with the role", do(s, "GET", "/api/sessions", nil, olivia), http.StatusOK)
	change(s, func(d *store.Directory) { setRoles(d, "olivia") })
	expect(t, "without a role", do(s, "GET", "/api/sessions", nil, olivia), http.StatusUnauthorized)
}

type items[T any] struct{ Items []T }

func TestRequestApproveRemove(t *testing.T) {
	t.Parallel()
	s := newServer(t)
	alice, paul, olivia := as(s, "alice"), as(s, "paul"), as(s, "olivia")
	ask := map[string]any{"device": "router1", "minutes": 30, "reason": "  replace a card  "}
	expect(t, "request", do(s, "POST", "/api/requests", ask, alice), http.StatusNoContent)
	expect(t, "same request again", do(s, "POST", "/api/requests", ask, alice), http.StatusConflict)

	p := decode[items[store.Request]](t, do(s, "GET", "/api/requests/pending", nil, paul)).Items
	if len(p) != 1 || p[0].Requester != "alice" || p[0].Reason != "replace a card" {
		t.Fatalf("got %+v", p)
	}
	expect(t, "approve", do(s, "POST", "/api/requests/1/approve", nil, paul), http.StatusNoContent)
	expect(t, "approve again", do(s, "POST", "/api/requests/1/approve", nil, paul), http.StatusConflict)
	if m := decode[items[store.Request]](t, do(s, "GET", "/api/requests/mine", nil, alice)).Items; len(m) != 1 || m[0].Status != "active" || m[0].DecidedBy != "paul" {
		t.Errorf("got %+v", m)
	}
	target := map[string]string{"user": "alice", "device": "router1"}
	expect(t, "remove", do(s, "POST", "/api/access/remove", target, olivia), http.StatusNoContent)
	expect(t, "remove again", do(s, "POST", "/api/access/remove", target, olivia), http.StatusConflict)
	if g, _ := s.db.ActiveGrant(context.Background(), "alice", "router1"); g != nil {
		t.Error("access remains")
	}
}

func TestNobodyDecidesOnTheirOwnRequest(t *testing.T) {
	t.Parallel()
	s := newServer(t)
	eve := as(s, "eve") // engineer and approver
	expect(t, "request", do(s, "POST", "/api/requests", map[string]any{"device": "router1", "minutes": 30, "reason": "x"}, eve), http.StatusNoContent)
	expect(t, "approve own", do(s, "POST", "/api/requests/1/approve", nil, eve), http.StatusForbidden)
	expect(t, "deny own", do(s, "POST", "/api/requests/1/deny", map[string]string{}, eve), http.StatusForbidden)
	expect(t, "deny", do(s, "POST", "/api/requests/1/deny", map[string]string{"note": "not today"}, as(s, "paul")), http.StatusNoContent)
	if m := decode[items[store.Request]](t, do(s, "GET", "/api/requests/mine", nil, eve)).Items; m[0].Status != "denied" || m[0].Note != "not today" {
		t.Errorf("got %+v", m)
	}
}

func TestOnlyOwnersDecide(t *testing.T) {
	t.Parallel()
	s := newServer(t)
	alice, paul, petra, sam, olivia := as(s, "alice"), as(s, "paul"), as(s, "petra"), as(s, "sam"), as(s, "olivia")
	ask := func() {
		t.Helper()
		expect(t, "request", do(s, "POST", "/api/requests", map[string]any{"device": "router1", "minutes": 30, "reason": "x"}, alice), http.StatusNoContent)
	}
	type pending struct {
		ID   int64
		Owns bool
	}
	sees := func(who func(*http.Request)) []pending {
		t.Helper()
		return decode[items[pending]](t, do(s, "GET", "/api/requests/pending", nil, who)).Items
	}
	target := map[string]string{"user": "alice", "device": "router1"}
	note := map[string]string{}

	ask()
	if p := sees(petra); p == nil || len(p) != 0 {
		t.Errorf("another team sees %+v", p)
	}
	if p := sees(paul); len(p) != 1 || !p[0].Owns {
		t.Errorf("the owner sees %+v", p)
	}
	if p := sees(sam); len(p) != 1 || p[0].Owns {
		t.Errorf("the team for all devices sees %+v", p)
	}
	// Another team cannot decide, even by guessing the number.
	expect(t, "approve by another team", do(s, "POST", "/api/requests/1/approve", nil, petra), http.StatusForbidden)
	expect(t, "deny by another team", do(s, "POST", "/api/requests/1/deny", note, petra), http.StatusForbidden)
	expect(t, "deny by the owner", do(s, "POST", "/api/requests/1/deny", note, paul), http.StatusNoContent)

	ask()
	expect(t, "approve by the team for all devices", do(s, "POST", "/api/requests/2/approve", nil, sam), http.StatusNoContent)
	canRemove := func(who func(*http.Request)) bool {
		t.Helper()
		d := decode[struct {
			Access []struct {
				CanRemove bool `json:"can_remove"`
			}
		}](t, do(s, "GET", "/api/devices/router1", nil, who))
		return len(d.Access) == 1 && d.Access[0].CanRemove
	}
	if canRemove(petra) || !canRemove(paul) || !canRemove(sam) || !canRemove(olivia) {
		t.Error("the Remove button is offered to the wrong people")
	}
	expect(t, "remove by another team", do(s, "POST", "/api/access/remove", target, petra), http.StatusForbidden)
	if g, _ := s.db.ActiveGrant(context.Background(), "alice", "router1"); g == nil {
		t.Fatal("another team removed the access")
	}
	expect(t, "remove by the owner", do(s, "POST", "/api/access/remove", target, paul), http.StatusNoContent)

	// Leaving the team takes effect immediately.
	ask()
	change(s, func(d *store.Directory) { d.Teams[0].Members = []string{"eve"} })
	expect(t, "approve after leaving the team", do(s, "POST", "/api/requests/3/approve", nil, paul), http.StatusForbidden)
}

func TestDeviceThatNobodyCanApprove(t *testing.T) {
	t.Parallel()
	s := newServer(t)
	change(s, func(d *store.Directory) {
		d.Teams = d.Teams[:1] // only North
		d.Teams[0].Members = []string{"eve"}
	})
	ask := map[string]any{"device": "router1", "minutes": 30, "reason": "x"}
	expect(t, "with an owner", do(s, "POST", "/api/requests", ask, as(s, "alice")), http.StatusNoContent)
	expect(t, "as the only owner", do(s, "POST", "/api/requests", ask, as(s, "eve")), http.StatusConflict)
}

func TestBadRequestsAreRefused(t *testing.T) {
	t.Parallel()
	s := newServer(t)
	alice := as(s, "alice")
	for name, body := range map[string]any{
		"unknown device": map[string]any{"device": "router9", "minutes": 30, "reason": "x"},
		"no time":        map[string]any{"device": "router1", "minutes": 0, "reason": "x"},
		"too long":       map[string]any{"device": "router1", "minutes": 481, "reason": "x"},
		"no reason":      map[string]any{"device": "router1", "minutes": 30, "reason": " \x00 "},
		"long reason":    map[string]any{"device": "router1", "minutes": 30, "reason": strings.Repeat("é", 501)},
		"not an object":  "x",
	} {
		expect(t, name, do(s, "POST", "/api/requests", body, alice), http.StatusBadRequest)
	}
}

func TestPersonAndDeviceDetails(t *testing.T) {
	t.Parallel()
	s := newServer(t)
	storetest.Grant(t, s.db, "alice", "router1", 30)
	olivia := as(s, "olivia")
	type details struct {
		User   string
		Roles  []string
		Device deviceInfo
		Live   []store.Session
		Access []store.Grant
		Given  []store.Given
		Past   []store.PastSession
	}
	w := do(s, "GET", "/api/people/alice", nil, olivia)
	if d := decode[details](t, w); d.User != "alice" || len(d.Roles) != 1 || len(d.Live) != 1 || len(d.Access) != 1 || len(d.Given) != 1 || d.Past == nil {
		t.Errorf("got %s", w.Body)
	}
	if d := decode[details](t, do(s, "GET", "/api/people/paul", nil, olivia)); len(d.Live) != 0 || len(d.Access) != 0 || len(d.Given) != 0 {
		t.Errorf("paul has someone else's activity: %+v", d)
	}
	w = do(s, "GET", "/api/devices/router1", nil, olivia)
	if d := decode[details](t, w); d.Device.Site != "north" || d.Device.Address == "" || len(d.Live) != 1 || len(d.Access) != 1 || len(d.Given) != 1 {
		t.Errorf("got %s", w.Body)
	}
	if strings.Contains(w.Body.String(), "secret-account") {
		t.Error("the device's account is visible")
	}
	expect(t, "unknown person", do(s, "GET", "/api/people/nobody", nil, olivia), http.StatusNotFound)
	expect(t, "unknown device", do(s, "GET", "/api/devices/router9", nil, olivia), http.StatusNotFound)
}

func TestDevicesWithTheirAccess(t *testing.T) {
	t.Parallel()
	s := newServer(t)
	change(s, func(d *store.Directory) {
		for i := range 60 {
			d.Devices = append(d.Devices, gateway.Device{Name: fmt.Sprintf("switch%02d", i), Site: "South", Username: "secret-account", SealedPassword: []byte{1}})
		}
	})
	storetest.Grant(t, s.db, "alice", "switch07", 30)
	storetest.Grant(t, s.db, "alice", "switch07", 60) // still one person
	storetest.Grant(t, s.db, "eve", "switch07", 30)
	olivia := as(s, "olivia")
	type list struct {
		Total int
		Items []struct {
			Name              string
			Access, Connected int
		}
	}
	w := do(s, "GET", "/api/access/devices", nil, olivia)
	all := decode[list](t, w)
	if all.Total != 61 || len(all.Items) != maxDevices {
		t.Fatalf("%d of %d devices", len(all.Items), all.Total)
	}
	if a, b := all.Items[0], all.Items[1]; a.Name != "router1" || a.Connected != 1 || b.Name != "switch07" || b.Access != 2 {
		t.Errorf("devices in use are not first: %+v %+v", a, b)
	}
	if strings.Contains(w.Body.String(), "secret-account") {
		t.Error("the devices' account is visible")
	}
	for find, n := range map[string]int{"SWITCH5": 10, "south": 60, "cisco": 1, "%20router1%20": 1, "nothing": 0} {
		if l := decode[list](t, do(s, "GET", "/api/access/devices?find="+find, nil, olivia)); l.Total != n || l.Items == nil {
			t.Errorf("%q found %d, want %d", find, l.Total, n)
		}
	}
}

func TestEndSession(t *testing.T) {
	t.Parallel()
	s := newServer(t)
	olivia := as(s, "olivia")
	for _, id := range []string{"8", "x", "-1", "0"} {
		expect(t, "session "+id, do(s, "POST", "/api/sessions/"+id+"/end", nil, olivia), http.StatusNotFound)
	}
	expect(t, "by a plain link", do(s, "GET", "/api/sessions/7/end", nil, olivia), http.StatusMethodNotAllowed)
	expect(t, "end", do(s, "POST", "/api/sessions/7/end", nil, olivia), http.StatusNoContent)
	if by := s.gw.(*fakeGateway).endedBy; by != "olivia" {
		t.Errorf("ended by %q", by)
	}
}

func TestPasswordGuessingIsPaused(t *testing.T) {
	t.Parallel()
	s := newServer(t)
	for range maxFailures {
		s.mayTry("olivia")
	}
	expect(t, "right password after many wrong ones", login(s, "olivia", password), http.StatusTooManyRequests)
	expect(t, "someone else", login(s, "paul", password), http.StatusNoContent)
}

func TestOtherWebsitesAreRefused(t *testing.T) {
	t.Parallel()
	s := newServer(t)
	expect(t, "other host name", do(s, "GET", "/", nil, func(r *http.Request) { r.Host = "evil.example" }), http.StatusForbidden)
	olivia := as(s, "olivia")
	expect(t, "request from another website", do(s, "POST", "/api/sessions/7/end", nil, func(r *http.Request) {
		olivia(r)
		r.Header.Set("Origin", "http://evil.example")
	}), http.StatusForbidden)
	if s.gw.(*fakeGateway).endedBy != "" {
		t.Error("another website ended a session")
	}
}

func TestReactAppIsServed(t *testing.T) {
	t.Parallel()
	s := newServer(t)
	w := do(s, "GET", "/", nil, nil)
	files := regexp.MustCompile(`/assets/[^"]+`).FindAllString(w.Body.String(), -1)
	if w.Code != http.StatusOK || len(files) < 2 {
		t.Fatalf("got %d with files %v; run npm run build in web", w.Code, files)
	}
	for _, f := range files {
		expect(t, f, do(s, "GET", f, nil, nil), http.StatusOK)
	}
	expect(t, "the file list", do(s, "GET", "/assets/", nil, nil), http.StatusNotFound)
}
