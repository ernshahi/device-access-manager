// Package dashboard is the web app's backend: engineers ask for access,
// approvers decide, operators see and end sessions, and administrators manage
// people and teams. It has no HTTPS yet, so
// it must only listen on this computer.
package dashboard

import (
	"cmp"
	"context"
	"crypto/rand"
	"embed"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"device-access-manager/internal/gateway"
	"device-access-manager/internal/store"
)

const (
	cookieName    = "dam_session"
	signInLasts   = 8 * time.Hour
	maxFailures   = 5 // wrong passwords for one name before a pause
	failureWindow = time.Minute
	maxDevices    = 50              // shown at once
	passwordWait  = 3 * time.Second // for others whose passwords are being checked
)

// The React app from the web folder, built with "npm run build".
//
//go:embed dist
var dist embed.FS

// Sessions is the part of the gateway the dashboard uses.
type Sessions interface {
	Live() []store.Session
	End(id uint64, by string) bool
	HistoryVersion() uint64
	Connect(user, device, from string, signIn store.SignIn, size gateway.Size, s gateway.Screen)
}

// Server is the web app's backend.
type Server struct {
	cfg *gateway.Config
	dir *gateway.Directory
	gw  Sessions
	db  *store.Store
	log *slog.Logger

	company   *company // nil if company sign-in is off
	maxPlayed int64

	checking chan struct{} // has room for the password checks at the same time

	mu       sync.Mutex
	failures map[string][]time.Time // recent wrong passwords, by name
}

// New prepares the backend.
func New(cfg *gateway.Config, dir *gateway.Directory, gw Sessions, db *store.Store, log *slog.Logger) *Server {
	return &Server{cfg: cfg, dir: dir, gw: gw, db: db, log: log, company: newCompany(cfg), maxPlayed: maxPlayed,
		failures: map[string][]time.Time{}, checking: make(chan struct{}, max(1, runtime.NumCPU()/4))}
}

// Serve runs the web app until ctx is cancelled.
func (s *Server) Serve(ctx context.Context, l net.Listener) error {
	hs := &http.Server{
		Handler:           s.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      10 * time.Second,
		IdleTimeout:       time.Minute,
	}
	stop := context.AfterFunc(ctx, func() { hs.Close() })
	defer stop()
	if err := hs.Serve(l); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

// Handler serves the app and its data.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	app, err := fs.Sub(dist, "dist")
	if err != nil {
		panic(err) // the folder is part of the program
	}
	files := http.FileServerFS(app)
	mux.Handle("GET /{$}", files)
	mux.Handle("GET /assets/{file}", files)
	mux.HandleFunc("POST /api/login", s.login)
	mux.HandleFunc("POST /api/logout", s.logout)
	mux.HandleFunc("GET /api/sign-in-options", s.signInOptions)
	mux.HandleFunc("GET /api/company/start", s.companyStart)
	mux.HandleFunc("GET "+CallbackPath, s.companyCallback)

	const engineer, approver, operator, admin, teamAdmin = gateway.RoleEngineer, gateway.RoleApprover, gateway.RoleOperator, gateway.RoleAdmin, gateway.RoleTeamAdmin
	s.route(mux, getMe, s.me, engineer, approver, operator, admin, teamAdmin)
	s.route(mux, postPassword, s.ownPassword, engineer, approver, operator, admin, teamAdmin)

	s.route(mux, "GET /api/my-key", s.ownKey, engineer)
	s.route(mux, "POST /api/my-key", s.changeOwnKey, engineer)
	s.route(mux, "GET /api/terminal/{device}", s.terminal, engineer)
	s.route(mux, "GET /api/devices", s.devices, engineer)
	s.route(mux, "GET /api/requests/mine", s.myRequests, engineer)
	s.route(mux, "POST /api/requests", s.createRequest, engineer)
	s.route(mux, "POST /api/requests/{id}/cancel", s.cancelRequest, engineer)

	s.route(mux, "GET /api/requests/pending", s.pendingRequests, approver)
	s.route(mux, "POST /api/requests/{id}/approve", s.approve, approver)
	s.route(mux, "POST /api/requests/{id}/deny", s.deny, approver)

	s.route(mux, "GET /api/access/devices", s.deviceAccess, approver, operator)
	s.route(mux, "POST /api/access/remove", s.removeAccess, approver, operator)
	s.route(mux, "GET /api/people/{name}", s.person, approver, operator)
	s.route(mux, "GET /api/devices/{name}", s.device, approver, operator)

	s.route(mux, "GET /api/sessions", s.sessions, operator)
	s.route(mux, "GET /api/history", s.history, operator)
	s.route(mux, "GET /api/recordings/{name}", s.recording, operator)
	s.route(mux, "POST /api/sessions/{id}/end", s.endSession, operator)

	s.route(mux, "GET /api/admin/people", s.people, admin)
	s.route(mux, "POST /api/admin/people", s.addPerson, admin)
	s.route(mux, "POST /api/admin/people/{name}", s.changePerson, admin)
	s.route(mux, "POST /api/admin/people/{name}/password", s.resetPassword, admin)
	s.route(mux, "POST /api/admin/people/{name}/turn-off", s.turnOff, admin)
	s.route(mux, "POST /api/admin/people/{name}/turn-on", s.turnOn, admin)
	s.route(mux, "POST /api/admin/teams", s.addTeam, admin)
	s.route(mux, "POST /api/admin/teams/change", s.changeTeam, admin)
	s.route(mux, "POST /api/admin/teams/remove", s.removeTeam, admin)
	s.route(mux, "POST /api/admin/teams/set-admin", s.setTeamAdmin, admin)

	// Team admins can do these for their own teams. The store checks that.
	s.route(mux, "GET /api/admin/teams", s.teams, admin, teamAdmin)
	s.route(mux, "GET /api/admin/teams/candidates", s.candidates, admin, teamAdmin)
	s.route(mux, "POST /api/admin/teams/add-member", s.addMember, admin, teamAdmin)
	s.route(mux, "POST /api/admin/teams/remove-member", s.removeMember, admin, teamAdmin)
	s.route(mux, "GET /api/admin/devices", s.manageDevices, admin, teamAdmin)
	s.route(mux, "POST /api/admin/devices", s.addDevice, admin, teamAdmin)
	s.route(mux, "POST /api/admin/devices/{name}", s.changeDevice, admin, teamAdmin)
	s.route(mux, "POST /api/admin/devices/{name}/turn-off", s.turnOffDevice, admin, teamAdmin)
	s.route(mux, "POST /api/admin/devices/{name}/turn-on", s.turnOnDevice, admin, teamAdmin)
	s.route(mux, "POST "+importPath, s.importDevices, admin, teamAdmin)
	s.route(mux, "GET /api/admin/changes", s.changes, admin)

	// Refuses requests that other websites send through the person's browser.
	protected := http.NewCrossOriginProtection().Handler(mux)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Without this, another website could point its own name at this
		// computer and act as if it were the web app.
		if !localHost(r.Host) {
			http.Error(w, "open the web app by its local address", http.StatusForbidden)
			return
		}
		h := w.Header()
		h.Set("Cache-Control", "no-store")
		h.Set("X-Content-Type-Options", "nosniff")
		// Mantine sets some styles from its code, so only styles may be inline.
		// The recording player uses WebAssembly; JavaScript's eval stays blocked.
		h.Set("Content-Security-Policy", "default-src 'none'; style-src 'self' 'unsafe-inline'; script-src 'self' 'wasm-unsafe-eval'; connect-src 'self'; form-action 'none'; frame-ancestors 'none'; base-uri 'none'")
		limit := int64(8192)
		if r.URL.Path == importPath { // only read once the person's role is checked
			limit = maxImport
		}
		r.Body = http.MaxBytesReader(w, r.Body, limit)
		protected.ServeHTTP(w, r)
	})
}

// failure is a problem to tell the person about.
type failure struct {
	code int
	text string
}

func (f failure) Error() string { return f.text }

var (
	notFound = failure{http.StatusNotFound, "This was not found."}
	busy     = failure{http.StatusServiceUnavailable, "Too many people are signing in. Try again in a moment."}
	notOwner = failure{http.StatusForbidden, "Only the team that owns this device can do this."}
)

// action answers a request from a person who is signed in and has the role. A
// nil answer means it worked and there is nothing to send.
type action func(r *http.Request, user string) (any, error)

// What someone can do before they have replaced the password they were given.
const (
	getMe        = "GET /api/me"
	postPassword = "POST /api/password"
)

// route adds an action that needs one of the roles. Every action goes through
// here, so none can miss the check.
func (s *Server) route(mux *http.ServeMux, pattern string, do action, roles ...gateway.Role) {
	mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
		in, err := s.signedIn(r)
		if err != nil {
			s.log.Error("a sign-in could not be checked", "error", err.Error())
			problem(w, http.StatusInternalServerError, "Something went wrong. Try again in a moment.")
			return
		}
		if in == nil {
			problem(w, http.StatusUnauthorized, "Sign in first.")
			return
		}
		user := in.User
		if in.MustChange && pattern != getMe && pattern != postPassword {
			problem(w, http.StatusForbidden, "Choose your own password first.")
			return
		}
		if !slices.ContainsFunc(roles, func(role gateway.Role) bool { return s.dir.HasRole(user, role) }) {
			problem(w, http.StatusForbidden, "Your role does not allow this.")
			return
		}
		out, err := do(r, user)
		var f failure
		switch {
		case err == nil && out == nil:
			w.WriteHeader(http.StatusNoContent)
		case err == nil:
			switch out := out.(type) {
			case io.ReadCloser:
				sendFile(w, out)
			case http.HandlerFunc:
				out(w, r)
			default:
				send(w, out)
			}
		case errors.As(err, &f):
			problem(w, f.code, f.text)
		case errors.Is(err, store.ErrOwnRequest):
			problem(w, http.StatusForbidden, "You cannot decide on your own request.")
		case errors.Is(err, store.ErrNotPending):
			problem(w, http.StatusConflict, "This request is no longer waiting for a decision.")
		case errors.Is(err, store.ErrDuplicate):
			problem(w, http.StatusConflict, "You already have a request waiting for this device.")
		case errors.Is(err, store.ErrTurnedOff):
			problem(w, http.StatusConflict, "The person or the device was turned off.")
		case errors.Is(err, store.ErrNoAccess):
			problem(w, http.StatusConflict, "This access has already ended.")
		default:
			s.log.Error("web request failed", "path", r.URL.Path, "error", err.Error())
			problem(w, http.StatusInternalServerError, "Something went wrong. Try again in a moment.")
		}
	})
}

// signedIn returns who is signed in, or nil.
func (s *Server) signedIn(r *http.Request) (*store.WebSession, error) {
	c, err := r.Cookie(cookieName)
	if err != nil {
		return nil, nil
	}
	in, err := s.db.WebSession(r.Context(), c.Value)
	if err != nil || in == nil || len(s.dir.Roles(in.User)) == 0 {
		return nil, err
	}
	return in, nil
}

const wrongPassword = "That name and password do not match."

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	var in struct{ User, Password string }
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		problem(w, http.StatusBadRequest, "The sign-in request could not be read.")
		return
	}
	name := in.User
	if !gateway.ValidName(name) { // nobody has it, so there is nothing to check
		problem(w, http.StatusUnauthorized, wrongPassword)
		return
	}
	log := s.log.With("user", name)
	free, ok := s.checkingPassword(r.Context())
	if !ok {
		log.Warn("web sign-in refused: too many at the same time")
		problem(w, busy.code, busy.text)
		return
	}
	defer free()
	if !s.mayTry(name) {
		log.Warn("web sign-in paused: too many wrong passwords")
		problem(w, http.StatusTooManyRequests, "Too many wrong passwords. Wait a minute, then try again.")
		return
	}
	hash, ok := s.dir.CheckPassword(name, in.Password)
	if !ok {
		log.Warn("web sign-in failed")
		problem(w, http.StatusUnauthorized, wrongPassword)
		return
	}
	s.forgive(name)
	expires := s.dir.PasswordExpires(name)
	if expires != nil && !time.Now().Before(*expires) {
		log.Warn("web sign-in refused: the password expired")
		problem(w, http.StatusForbidden, "This password has expired. Ask an administrator for a new one.")
		return
	}
	if len(s.dir.Roles(name)) == 0 {
		log.Warn("web sign-in refused: no role")
		problem(w, http.StatusForbidden, "You have not been given a role yet.")
		return
	}
	err := s.start(w, r, name, store.Credential{PasswordHash: hash})
	if errors.Is(err, store.ErrNotFound) {
		log.Warn("web sign-in refused: the password was replaced meanwhile")
		problem(w, http.StatusUnauthorized, wrongPassword)
		return
	}
	if err != nil {
		log.Error("web sign-in failed", "error", err.Error())
		problem(w, http.StatusInternalServerError, "Something went wrong. Try again in a moment.")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// checkingPassword waits for a turn to check a password. The checks are slow on
// purpose, and must leave the processor free for the sessions on devices.
func (s *Server) checkingPassword(ctx context.Context) (free func(), ok bool) {
	ctx, cancel := context.WithTimeout(ctx, passwordWait)
	defer cancel()
	select {
	case s.checking <- struct{}{}:
		return func() { <-s.checking }, true
	case <-ctx.Done():
		return nil, false
	}
}

// start signs the person in, once they have shown the credential.
func (s *Server) start(w http.ResponseWriter, r *http.Request, user string, c store.Credential) error {
	token := rand.Text()
	if err := s.db.StartWebSession(r.Context(), token, user, c, signInLasts); err != nil {
		return err
	}
	s.log.Info("web sign-in", "user", user, "company_account", c.CompanyID != "")
	setCookie(w, token, int(signInLasts.Seconds()))
	return nil
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(cookieName); err == nil {
		if err := s.db.EndWebSession(r.Context(), c.Value); err != nil {
			s.log.Error("sign-out failed", "error", err.Error())
			problem(w, http.StatusInternalServerError, "You could not be signed out. Try again in a moment.")
			return
		}
	}
	setCookie(w, "", -1)
	w.WriteHeader(http.StatusNoContent)
}

// forgive forgets wrong passwords after a right one.
func (s *Server) forgive(name string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.failures, name)
}

// mayTry limits password guessing. An attempt counts before it is checked, so
// many at the same time cannot slip through; signing in clears the count.
func (s *Server) mayTry(name string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	for n, times := range s.failures {
		if now.Sub(times[len(times)-1]) > failureWindow {
			delete(s.failures, n)
		}
	}
	if len(s.failures[name]) >= maxFailures {
		return false
	}
	s.failures[name] = append(s.failures[name], now)
	return true
}

func (s *Server) me(r *http.Request, user string) (any, error) {
	in, err := s.signedIn(r)
	if err != nil {
		return nil, err
	}
	return map[string]any{"user": user, "roles": s.dir.Roles(user),
		"must_change": in != nil && in.MustChange, "has_password": s.dir.PasswordHash(user) != ""}, nil
}

// deviceInfo is what may be shown about a device: never its account.
type deviceInfo struct {
	Name    string `json:"name"`
	Vendor  string `json:"vendor"`
	Site    string `json:"site"`
	Owner   string `json:"owner"`
	Address string `json:"address,omitempty"`
}

// find returns the devices that match what was typed in a search field.
func (s *Server) find(r *http.Request) []deviceInfo {
	find := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("find")))
	out := []deviceInfo{}
	for _, d := range s.dir.Devices() {
		if strings.Contains(strings.ToLower(d.Name+"\n"+d.Site+"\n"+d.Vendor+"\n"+d.Owner), find) {
			out = append(out, deviceInfo{Name: d.Name, Vendor: d.Vendor, Site: d.Site, Owner: d.Owner})
		}
	}
	return out
}

// devices finds devices to ask for. The list is cut, because a company can have
// a hundred thousand.
func (s *Server) devices(r *http.Request, _ string) (any, error) {
	found := s.find(r)
	// The device with exactly this name first, or it could be cut off.
	name := strings.TrimSpace(r.URL.Query().Get("find"))
	if i := slices.IndexFunc(found, func(d deviceInfo) bool { return strings.EqualFold(d.Name, name) }); i > 0 {
		found[0], found[i] = found[i], found[0]
	}
	return map[string]any{"total": len(found), "items": found[:min(len(found), maxDevices)]}, nil
}

func (s *Server) myRequests(r *http.Request, user string) (any, error) {
	type item struct {
		store.Request
		Owner string `json:"owner"` // who decides
	}
	mine, err := s.db.MyRequests(r.Context(), user)
	out := []item{}
	for _, q := range mine {
		v := item{Request: q}
		if d := s.dir.Device(q.Device); d != nil {
			v.Owner = d.Owner
		}
		out = append(out, v)
	}
	return withNow(out, err)
}

// pendingRequests returns the requests this approver may decide on.
func (s *Server) pendingRequests(r *http.Request, user string) (any, error) {
	type item struct {
		store.Request
		Owner string `json:"owner"`
		Owns  bool   `json:"owns"` // false if they decide in place of the owners
	}
	all, teams := s.dir.DecidesOn(user)
	waiting, err := s.db.PendingRequests(r.Context(), all, teams)
	out := []item{}
	for _, q := range waiting {
		if d := s.dir.Device(q.Device); d != nil && s.dir.MayDecide(user, q.Device) {
			out = append(out, item{q, d.Owner, s.dir.Owns(user, q.Device)})
		}
	}
	return withNow(out, err)
}

// deviceAccess finds devices, and says how many people have access to each and
// are connected. Devices in use come first, and the list is cut.
func (s *Server) deviceAccess(r *http.Request, _ string) (any, error) {
	type row struct {
		deviceInfo
		Access    int `json:"access"`
		Connected int `json:"connected"`
	}
	people, err := s.db.PeopleWithAccess(r.Context())
	if err != nil {
		return nil, err
	}
	connected := map[string]int{}
	for _, v := range s.gw.Live() {
		connected[v.Device]++
	}
	found := []row{}
	for _, d := range s.find(r) {
		found = append(found, row{d, people[d.Name], connected[d.Name]})
	}
	slices.SortStableFunc(found, func(a, b row) int {
		return cmp.Or(cmp.Compare(b.Connected, a.Connected), cmp.Compare(b.Access, a.Access), cmp.Compare(a.Name, b.Name))
	})
	return map[string]any{"total": len(found), "items": found[:min(len(found), maxDevices)]}, nil
}

// withNow adds the gateway's clock, so that time left is right even if the
// person's own clock is wrong.
func withNow[T any](items []T, err error) (any, error) {
	return map[string]any{"now": time.Now(), "items": items}, err
}

func (s *Server) createRequest(r *http.Request, user string) (any, error) {
	var in struct {
		Device  string
		Minutes int
		Reason  string
	}
	if err := read(r, &in); err != nil {
		return nil, err
	}
	reason, err := text(in.Reason)
	if err != nil {
		return nil, err
	}
	switch {
	case s.dir.Device(in.Device) == nil:
		return nil, failure{http.StatusBadRequest, "Choose a device from the list."}
	case in.Minutes < 1 || in.Minutes > store.MaxMinutes:
		return nil, failure{http.StatusBadRequest, "Choose a time of up to 8 hours."}
	case reason == "":
		return nil, failure{http.StatusBadRequest, "Say why you need access."}
	}
	if !s.dir.CanBeDecided(user, in.Device) {
		return nil, failure{http.StatusConflict, "Nobody can approve access to this device yet. Ask your administrator to give it an owner."}
	}
	if err := s.db.CreateRequest(r.Context(), user, in.Device, in.Minutes, reason); err != nil {
		return nil, err
	}
	s.log.Info("access requested", "user", user, "device", in.Device, "minutes", in.Minutes)
	return nil, nil
}

func (s *Server) cancelRequest(r *http.Request, user string) (any, error) {
	id, err := number(r)
	if err != nil {
		return nil, err
	}
	return nil, s.db.CancelRequest(r.Context(), id, user)
}

// decidable returns the request in the address, if this approver may decide on it.
func (s *Server) decidable(r *http.Request, user string) (id int64, how slog.Attr, err error) {
	if id, err = number(r); err != nil {
		return 0, how, err
	}
	device, err := s.db.RequestedDevice(r.Context(), id)
	if err != nil {
		return 0, how, err
	}
	if !s.dir.MayDecide(user, device) {
		s.log.Warn("decision refused: not an owner", "request", id, "device", device, "by", user)
		return 0, how, notOwner
	}
	return id, slog.Bool("as_owner", s.dir.Owns(user, device)), nil
}

func (s *Server) approve(r *http.Request, user string) (any, error) {
	id, how, err := s.decidable(r, user)
	if err != nil {
		return nil, err
	}
	if err := s.db.Approve(r.Context(), id, user); err != nil {
		return nil, err
	}
	s.log.Info("access approved", "request", id, "by", user, how)
	return nil, nil
}

func (s *Server) deny(r *http.Request, user string) (any, error) {
	id, how, err := s.decidable(r, user)
	if err != nil {
		return nil, err
	}
	var in struct{ Note string }
	if err := read(r, &in); err != nil {
		return nil, err
	}
	note, err := text(in.Note)
	if err != nil {
		return nil, err
	}
	if err := s.db.Deny(r.Context(), id, user, note); err != nil {
		return nil, err
	}
	s.log.Info("access denied by approver", "request", id, "by", user, how)
	return nil, nil
}

func (s *Server) removeAccess(r *http.Request, user string) (any, error) {
	var in struct{ User, Device string }
	if err := read(r, &in); err != nil {
		return nil, err
	}
	if !s.mayRemove(user, in.Device) {
		s.log.Warn("removal refused: not an owner", "user", in.User, "device", in.Device, "by", user)
		return nil, notOwner
	}
	if err := s.db.RemoveAccess(r.Context(), in.User, in.Device, user); err != nil {
		return nil, err
	}
	s.log.Info("access removed", "user", in.User, "device", in.Device, "by", user)
	return nil, nil
}

// mayRemove: operators can remove any access, because they act in emergencies.
func (s *Server) mayRemove(user, device string) bool {
	return s.dir.HasRole(user, gateway.RoleOperator) || s.dir.MayDecide(user, device)
}

func (s *Server) sessions(*http.Request, string) (any, error) {
	return map[string]any{"now": time.Now(), "sessions": s.gw.Live(), "history_version": s.gw.HistoryVersion()}, nil
}

func (s *Server) history(r *http.Request, _ string) (any, error) {
	// The version is read first: a change in between is then fetched again.
	version := s.gw.HistoryVersion()
	past, err := s.db.PastSessions(r.Context(), store.Filter{}, 200)
	return map[string]any{"version": version, "sessions": past}, err
}

func (s *Server) endSession(r *http.Request, user string) (any, error) {
	id, err := number(r)
	if err != nil {
		return nil, err
	}
	if !s.gw.End(uint64(id), user) {
		return nil, notFound
	}
	return nil, nil
}

func (s *Server) person(r *http.Request, user string) (any, error) {
	name := r.PathValue("name")
	p, err := s.db.Person(r.Context(), name)
	if errors.Is(err, store.ErrNotFound) {
		return nil, notFound
	}
	if err != nil {
		return nil, err
	}
	out, err := s.activity(r, user, store.Filter{User: name})
	if err != nil {
		return nil, err
	}
	out["user"], out["roles"], out["turned_off"] = name, p.Roles, p.TurnedOff != nil
	return out, nil
}

func (s *Server) device(r *http.Request, user string) (any, error) {
	d := s.dir.Device(r.PathValue("name"))
	if d == nil {
		return nil, notFound
	}
	out, err := s.activity(r, user, store.Filter{Device: d.Name})
	if err != nil {
		return nil, err
	}
	out["device"] = deviceInfo{Name: d.Name, Vendor: d.Vendor, Site: d.Site, Owner: d.Owner, Address: d.Address}
	out["owners"] = s.dir.Owners(d.Name)
	return out, nil
}

// activity is what a person has done, or what was done on a device, as shown to viewer.
func (s *Server) activity(r *http.Request, viewer string, f store.Filter) (map[string]any, error) {
	live := slices.DeleteFunc(s.gw.Live(), func(v store.Session) bool {
		return f.User != "" && v.User != f.User || f.Device != "" && v.Device != f.Device
	})
	grants, err := s.db.ActiveGrants(r.Context(), f)
	if err != nil {
		return nil, err
	}
	type grant struct {
		store.Grant
		CanRemove bool `json:"can_remove"`
	}
	access := []grant{}
	for _, g := range grants {
		access = append(access, grant{g, s.mayRemove(viewer, g.Device)})
	}
	past, err := s.db.PastSessions(r.Context(), f, 5)
	if err != nil {
		return nil, err
	}
	given, err := s.db.GivenAccess(r.Context(), f, 50)
	if err != nil {
		return nil, err
	}
	return map[string]any{"now": time.Now(), "live": live, "access": access, "given": given, "past": past}, nil
}

func number(r *http.Request) (int64, error) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id < 1 {
		return 0, notFound
	}
	return id, nil
}

func read(r *http.Request, into any) error {
	if err := json.NewDecoder(r.Body).Decode(into); err != nil {
		if big := (*http.MaxBytesError)(nil); errors.As(err, &big) {
			return failure{http.StatusRequestEntityTooLarge, "This is too large."}
		}
		return failure{http.StatusBadRequest, "The request could not be read."}
	}
	return nil
}

// text tidies something a person wrote and checks its length.
func text(s string) (string, error) {
	s = strings.TrimSpace(strings.ReplaceAll(s, "\x00", ""))
	if utf8.RuneCountInString(s) > store.MaxText {
		return "", failure{http.StatusBadRequest, "Use at most 500 characters."}
	}
	return s, nil
}

func setCookie(w http.ResponseWriter, value string, maxAge int) {
	// Secure must be added together with HTTPS.
	http.SetCookie(w, &http.Cookie{
		Name: cookieName, Value: value, Path: "/", MaxAge: maxAge,
		HttpOnly: true, SameSite: http.SameSiteStrictMode,
	})
}

func send(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(v)
}

func problem(w http.ResponseWriter, code int, text string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(map[string]string{"error": text})
}

func localHost(hostport string) bool {
	host, _, err := net.SplitHostPort(hostport)
	if err != nil {
		host = hostport
	}
	ip := net.ParseIP(host)
	return host == "localhost" || (ip != nil && ip.IsLoopback())
}
