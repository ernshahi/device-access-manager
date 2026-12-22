package gateway

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"device-access-manager/internal/fakedevice"
	"device-access-manager/internal/store"
	"device-access-manager/internal/storetest"
)

func TestMain(m *testing.M) { storetest.Main(m) }

const devicePassword = "device-secret-for-tests"

type env struct {
	dir    string
	addr   string
	alice  ssh.Signer
	device *fakedevice.Device
	logs   *safeBuffer
	g      *Gateway
	live   func() []store.Session
	end    func(id uint64, by string) bool
	db     *store.Store
	dbURL  string
	stop   func()
}

type safeBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *safeBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *safeBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

func newKey(t *testing.T) (ssh.Signer, []byte) {
	t.Helper()
	_, k, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	block, err := ssh.MarshalPrivateKey(k, "")
	if err != nil {
		t.Fatal(err)
	}
	s, err := ssh.NewSignerFromKey(k)
	if err != nil {
		t.Fatal(err)
	}
	return s, pem.EncodeToMemory(block)
}

func pub(s ssh.Signer) string { return string(ssh.MarshalAuthorizedKey(s.PublicKey())) }

// start runs a gateway and an imitation device. Alice has access to router1 for
// the given time, or none if it is 0; change may alter the configuration first.
func start(t *testing.T, access time.Duration, change func(*Config)) *env {
	t.Helper()
	e := &env{dir: t.TempDir(), logs: &safeBuffer{}}
	var gwPEM []byte
	e.alice, _ = newKey(t)
	_, gwPEM = newKey(t)
	devKey, _ := newKey(t)

	dl, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	e.device = &fakedevice.Device{Name: "router1", Username: "gw", Password: devicePassword, HostKey: devKey}
	go e.device.Serve(dl)

	e.db, e.dbURL = storetest.New(t)
	if access != 0 {
		storetest.Grant(t, e.db, "alice", "router1", 30)
		storetest.Exec(t, e.dbURL, fmt.Sprintf(`UPDATE grants SET starts_at = now() - interval '1 hour', ends_at = now() + interval '%d ms'`, access.Milliseconds()))
	}
	cfg := &Config{
		Listen: "127.0.0.1:0", HostKeyFile: "gw", RecordingsDir: "recordings", EncryptionKey: KeySource{File: "enc"}, DatabaseURL: e.dbURL,
		Users:   []User{{Name: "alice", Roles: []Role{RoleEngineer}, AuthorizedKey: pub(e.alice)}},
		Devices: []DeviceEntry{{Device{Name: "router1", Address: dl.Addr().String(), Username: "gw", HostKey: pub(devKey)}, "pw"}},
	}
	if change != nil {
		change(cfg)
	}
	b, _ := json.Marshal(cfg)
	for name, data := range map[string][]byte{"gw": gwPEM, "pw": []byte(devicePassword + "\n"), "c.json": b} {
		if err := os.WriteFile(filepath.Join(e.dir, name), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := NewEncryptionKey(filepath.Join(e.dir, "enc")); err != nil {
		t.Fatal(err)
	}
	loaded, err := LoadConfig(filepath.Join(e.dir, "c.json"))
	if err != nil {
		t.Fatal(err)
	}
	g, err := New(loaded, e.db, slog.New(slog.NewTextHandler(e.logs, nil)))
	if err != nil {
		t.Fatal(err)
	}
	l, err := net.Listen("tcp", loaded.Listen)
	if err != nil {
		t.Fatal(err)
	}
	e.addr = l.Addr().String()
	ctx, cancel := context.WithCancel(context.Background())
	served := make(chan struct{})
	e.g, e.live, e.end = g, g.Live, g.End
	go func() { g.Serve(ctx, l); close(served) }()
	e.stop = func() {
		cancel()
		select {
		case <-served:
		case <-time.After(5 * time.Second):
			t.Error("the gateway did not stop")
		}
	}
	t.Cleanup(func() { e.stop(); dl.Close() })
	return e
}

func (e *env) dial(login string, key ssh.Signer) (*ssh.Client, error) {
	return ssh.Dial("tcp", e.addr, &ssh.ClientConfig{
		User: login, Auth: []ssh.AuthMethod{ssh.PublicKeys(key)},
		HostKeyCallback: ssh.InsecureIgnoreHostKey(), Timeout: 5 * time.Second,
	})
}

type shell struct {
	client *ssh.Client
	s      *ssh.Session
	in     io.WriteCloser
	out    *safeBuffer
	done   chan error
}

func (e *env) shell(t *testing.T) *shell { return e.shellAs(t, "alice@router1") }

func (e *env) shellAs(t *testing.T, login string) *shell {
	t.Helper()
	c, err := e.dial(login, e.alice)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	s, err := c.NewSession()
	if err != nil {
		t.Fatal(err)
	}
	sh := &shell{client: c, s: s, out: &safeBuffer{}, done: make(chan error, 1)}
	s.Stdout, s.Stderr = sh.out, sh.out
	sh.in, _ = s.StdinPipe()
	if err := s.RequestPty("xterm", 24, 80, ssh.TerminalModes{ssh.ECHO: 1}); err != nil {
		t.Fatal(err)
	}
	if err := s.Shell(); err != nil {
		t.Fatal(err)
	}
	go func() { sh.done <- s.Wait() }()
	return sh
}

func (s *shell) wait(t *testing.T, limit time.Duration) error {
	t.Helper()
	select {
	case err := <-s.done:
		return err
	case <-time.After(limit):
		t.Fatalf("the session did not end; output: %q", s.out)
		return nil
	}
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatalf("timed out waiting for: %s", what)
}

func (e *env) recordings(t *testing.T) string {
	t.Helper()
	files, _ := filepath.Glob(filepath.Join(e.dir, "recordings", "*.cast"))
	var all strings.Builder
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		all.Write(b)
	}
	return all.String()
}

func TestSessionIsRelayedAndRecorded(t *testing.T) {
	t.Parallel()
	e := start(t, time.Minute, nil)
	sh := e.shell(t)
	io.WriteString(sh.in, "show version\r")
	eventually(t, "command output", func() bool { return strings.Contains(sh.out.String(), "uptime is") })
	if err := sh.s.WindowChange(40, 120); err != nil {
		t.Fatal(err)
	}
	eventually(t, "resize in the recording", func() bool { return strings.Contains(e.recordings(t), `"r","120x40"`) })
	io.WriteString(sh.in, "exit\r")
	if err := sh.wait(t, 5*time.Second); err != nil {
		t.Errorf("session ended with %v", err)
	}
	e.stop()
	rec := e.recordings(t)
	if !strings.Contains(rec, "uptime is") {
		t.Errorf("output missing from the recording: %s", rec)
	}
	for where, text := range map[string]string{"output": sh.out.String(), "recording": rec, "logs": e.logs.String()} {
		if strings.Contains(text, devicePassword) {
			t.Errorf("the device password appeared in the %s", where)
		}
	}
	if !strings.Contains(e.logs.String(), "user=alice device=router1") {
		t.Errorf("the log does not name the person and device: %s", e.logs)
	}
}

func TestAccessDeniedWithoutActiveGrant(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		login  string
		access time.Duration
		change func(*Config)
	}{
		"no grant":        {"alice@router1", 0, nil},
		"not an engineer": {"alice@router1", time.Minute, func(c *Config) { c.Users[0].Roles = []Role{RoleOperator} }},
		"expired grant":   {"alice@router1", -time.Second, nil},
		"unknown device":  {"alice@router9", time.Minute, nil},
		"no device":       {"alice", time.Minute, nil},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := start(t, tc.access, tc.change)
			sh := e.shellAs(t, tc.login)
			if err := sh.wait(t, 5*time.Second); err == nil {
				t.Error("the session succeeded")
			}
			if !strings.Contains(sh.out.String(), "no active access") {
				t.Errorf("output: %q", sh.out)
			}
			if e.device.Logins() != 0 {
				t.Error("the gateway logged in to the device")
			}
		})
	}
}

func TestLiveSessionEndsWhenAccessExpires(t *testing.T) {
	t.Parallel()
	e := start(t, 2*time.Second, nil)
	sh := e.shell(t)
	eventually(t, "device prompt", func() bool { return strings.Contains(sh.out.String(), "router1>") })
	if err := sh.wait(t, 5*time.Second); err == nil {
		t.Error("the session ended as if nothing was wrong")
	}
	if !strings.Contains(sh.out.String(), "access has expired") {
		t.Errorf("output: %q", sh.out)
	}
	eventually(t, "device connection to close", func() bool { return e.device.Active() == 0 })
}

func TestExpiryWorksWhenEngineerStopsReading(t *testing.T) {
	t.Parallel()
	e := start(t, 2*time.Second, nil)
	c, err := e.dial("alice@router1", e.alice)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	s, _ := c.NewSession()
	in, _ := s.StdinPipe()
	s.StdoutPipe() // never read, so the output backs up
	s.RequestPty("xterm", 24, 80, nil)
	if err := s.Shell(); err != nil {
		t.Fatal(err)
	}
	go func() {
		for {
			if _, err := io.WriteString(in, "show ip interface brief\r"); err != nil {
				return
			}
		}
	}()
	eventually(t, "device login", func() bool { return e.device.Active() == 1 })
	eventually(t, "device connection to close", func() bool { return e.device.Active() == 0 })
}

func TestWrongKeyIsRejected(t *testing.T) {
	t.Parallel()
	e := start(t, time.Minute, nil)
	other, _ := newKey(t)
	if c, err := e.dial("alice@router1", other); err == nil {
		c.Close()
		t.Error("signed in with the wrong key")
	}
	if c, err := e.dial("mallory@router1", e.alice); err == nil {
		c.Close()
		t.Error("signed in as an unknown user")
	}
}

func TestUserWithoutKeyCannotUseSSH(t *testing.T) {
	t.Parallel()
	e := start(t, time.Minute, func(c *Config) { c.Users = append(c.Users, User{Name: "olivia", Roles: []Role{RoleOperator}}) })
	if c, err := e.dial("olivia@router1", e.alice); err == nil {
		c.Close()
		t.Error("signed in without a key on file")
	}
}

func TestChangedDeviceHostKeyIsRefused(t *testing.T) {
	t.Parallel()
	other, _ := newKey(t)
	e := start(t, time.Minute, func(c *Config) { c.Devices[0].HostKey = pub(other) })
	sh := e.shell(t)
	if err := sh.wait(t, 5*time.Second); err == nil {
		t.Error("the session succeeded")
	}
	if e.device.Logins() != 0 {
		t.Error("the password was sent to an unknown device")
	}
}

func TestWaysAroundTheRecordingAreRefused(t *testing.T) {
	t.Parallel()
	e := start(t, time.Minute, nil)
	c, err := e.dial("alice@router1", e.alice)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if fwd, err := c.Dial("tcp", "127.0.0.1:22"); err == nil {
		fwd.Close()
		t.Error("port forwarding was allowed")
	}
	if l, err := c.Listen("tcp", "127.0.0.1:0"); err == nil {
		l.Close()
		t.Error("remote port forwarding was allowed")
	}
	s, err := c.NewSession()
	if err != nil {
		t.Fatal(err)
	}
	if s.Run("show version") == nil {
		t.Error("a direct command was allowed")
	}
	if s2, err := c.NewSession(); err == nil {
		s2.Close()
		t.Error("a second session was allowed")
	}
	if e.device.Logins() != 0 {
		t.Error("the gateway logged in to the device")
	}
}

func TestNoRecordingMeansNoSession(t *testing.T) {
	t.Parallel()
	e := start(t, time.Minute, nil)
	dir := filepath.Join(e.dir, "recordings")
	if err := os.Remove(dir); err != nil {
		t.Fatal(err)
	}
	sh := e.shell(t)
	if err := sh.wait(t, 5*time.Second); err == nil {
		t.Error("the session succeeded")
	}
	if e.device.Logins() != 0 {
		t.Error("the gateway logged in to the device")
	}
}

func TestDeviceConnectionClosesWhenEngineerLeaves(t *testing.T) {
	t.Parallel()
	e := start(t, time.Minute, nil)
	sh := e.shell(t)
	eventually(t, "device login", func() bool { return e.device.Active() == 1 })
	eventually(t, "live session", func() bool { return len(e.live()) == 1 })
	sh.client.Close()
	eventually(t, "device connection to close", func() bool { return e.device.Active() == 0 })
	eventually(t, "history", func() bool { return len(e.history(t)) == 1 })
	if h := e.history(t); h[0].Reason != reasonLeft {
		t.Errorf("the reason is %q", h[0].Reason)
	}
}

func TestStoppingTheGatewayEndsSessions(t *testing.T) {
	t.Parallel()
	e := start(t, time.Minute, nil)
	e.shell(t)
	eventually(t, "live session", func() bool { return len(e.live()) == 1 })
	e.stop()
	eventually(t, "device connection to close", func() bool { return e.device.Active() == 0 })
	if log := e.logs.String(); !strings.Contains(log, reasonStopped) || strings.Contains(log, reasonLeft) {
		t.Errorf("the log gives the wrong reason: %s", log)
	}
}

func TestOperatorEndsOneSession(t *testing.T) {
	t.Parallel()
	e := start(t, time.Minute, nil)
	first := e.shell(t)
	eventually(t, "first session", func() bool { return len(e.live()) == 1 })
	second := e.shell(t)
	eventually(t, "second session", func() bool { return len(e.live()) == 2 })
	id := e.live()[0].ID
	if !e.end(id, "olivia") {
		t.Fatal("the session was not found")
	}
	if err := first.wait(t, 5*time.Second); err == nil {
		t.Error("the session ended as if nothing was wrong")
	}
	if !strings.Contains(first.out.String(), "an operator ended it") {
		t.Errorf("output: %q", first.out)
	}
	eventually(t, "log entry", func() bool { return strings.Contains(e.logs.String(), "ended_by=olivia") })
	eventually(t, "one device connection to close", func() bool { return e.device.Active() == 1 })
	if e.end(id, "olivia") {
		t.Error("a closed session was ended again")
	}
	// The other session still works.
	io.WriteString(second.in, "show version\r")
	eventually(t, "output in the other session", func() bool { return strings.Contains(second.out.String(), "uptime is") })
}

func TestLiveListFollowsSessions(t *testing.T) {
	t.Parallel()
	e := start(t, 4*time.Second, func(c *Config) { c.Devices[0].Site = "north" })
	if n := len(e.live()); n != 0 {
		t.Fatalf("%d sessions before anyone connected", n)
	}
	denied := e.shellAs(t, "alice@router9")
	denied.wait(t, 5*time.Second)
	if n := len(e.live()); n != 0 {
		t.Errorf("a refused session was listed")
	}
	first := e.shell(t)
	eventually(t, "first session", func() bool { return len(e.live()) == 1 })
	e.shell(t)
	eventually(t, "second session", func() bool { return len(e.live()) == 2 })
	got := e.live()
	if s := got[0]; s.User != "alice" || s.Device != "router1" || s.Site != "north" || s.From == "" || !s.AccessEnds.After(s.Started) {
		t.Errorf("unexpected details: %+v", s)
	}
	first.client.Close()
	eventually(t, "first session to leave the list", func() bool { return len(e.live()) == 1 })
	if e.live()[0].ID != got[1].ID {
		t.Error("the wrong session was removed")
	}
	eventually(t, "expired session to leave the list", func() bool { return len(e.live()) == 0 })
}

func TestUnsafeConfigIsRefused(t *testing.T) {
	t.Parallel()
	alice, _ := newKey(t)
	_, gwPEM := newKey(t)
	for name, change := range map[string]func(c *Config, dir string){
		"public address":   func(c *Config, _ string) { c.Listen = "0.0.0.0:2222" },
		"public dashboard": func(c *Config, _ string) { c.Dashboard = "0.0.0.0:8222" },
		"unknown role":     func(c *Config, _ string) { c.Users[0].Roles = []Role{"boss"} },
		"plain password":   func(c *Config, _ string) { c.Users[0].PasswordHash = "secret" },
		"path in name":     func(c *Config, _ string) { c.Devices[0].Name = "../x" },
		"readable key": func(_ *Config, dir string) {
			os.Chmod(filepath.Join(dir, "enc"), 0o644)
		},
		"no key":        func(c *Config, _ string) { c.EncryptionKey.File = "gw" },
		"unknown owner": func(c *Config, _ string) { c.Devices[0].Owner = "West" },
		"readable secret": func(_ *Config, dir string) {
			os.Chmod(filepath.Join(dir, "pw"), 0o644)
		},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			os.WriteFile(filepath.Join(dir, "gw"), gwPEM, 0o600)
			os.WriteFile(filepath.Join(dir, "pw"), []byte("x"), 0o600)
			NewEncryptionKey(filepath.Join(dir, "enc"))
			c := &Config{
				Listen: "127.0.0.1:0", HostKeyFile: "gw", RecordingsDir: "rec", EncryptionKey: KeySource{File: "enc"}, DatabaseURL: "postgres:///x",
				Users:   []User{{Name: "alice", Roles: []Role{RoleEngineer}, AuthorizedKey: pub(alice)}},
				Devices: []DeviceEntry{{Device{Name: "r", HostKey: pub(alice)}, "pw"}},
			}
			load := func() error {
				b, _ := json.Marshal(c)
				path := filepath.Join(dir, "c.json")
				os.WriteFile(path, b, 0o600)
				loaded, err := LoadConfig(path)
				if err == nil {
					_, err = loaded.directory(NewDirectory(store.Directory{}))
				}
				return err
			}
			if err := load(); err != nil {
				t.Fatalf("the safe version was refused: %v", err)
			}
			change(c, dir)
			if load() == nil {
				t.Error("accepted")
			}
		})
	}
}

func (e *env) history(t *testing.T) []store.PastSession {
	t.Helper()
	p, err := e.db.PastSessions(context.Background(), store.Filter{}, 200)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestEndedSessionsEnterHistory(t *testing.T) {
	t.Parallel()
	e := start(t, time.Minute, nil)
	sh := e.shell(t)
	eventually(t, "live session", func() bool { return len(e.live()) == 1 })
	if len(e.history(t)) != 0 {
		t.Error("a live session is in the history")
	}
	before := e.g.HistoryVersion()
	e.end(e.live()[0].ID, "olivia")
	sh.wait(t, 5*time.Second)
	eventually(t, "session to leave the live list", func() bool { return len(e.live()) == 0 })
	h := e.history(t)
	if len(h) != 1 || h[0].User != "alice" || h[0].Device != "router1" || h[0].Reason != reasonOperator || h[0].EndedBy != "olivia" || h[0].Ended == nil {
		t.Errorf("got %+v", h)
	}
	if e.g.HistoryVersion() == before {
		t.Error("the version did not change")
	}
}

func TestStoppedSessionsEnterHistory(t *testing.T) {
	t.Parallel()
	e := start(t, time.Minute, nil)
	e.shell(t)
	eventually(t, "live session", func() bool { return len(e.live()) == 1 })
	e.stop()
	if h := e.history(t); len(h) != 1 || h[0].Reason != reasonStopped {
		t.Errorf("got %+v", h)
	}
}

func TestRemovedAccessEndsSessionAndBlocksReturn(t *testing.T) {
	t.Parallel()
	e := start(t, time.Minute, nil)
	sh := e.shell(t)
	eventually(t, "live session", func() bool { return len(e.live()) == 1 })
	if err := e.db.RemoveAccess(context.Background(), "alice", "router1", "olivia"); err != nil {
		t.Fatal(err)
	}
	if err := sh.wait(t, 5*time.Second); err == nil {
		t.Error("the session ended as if nothing was wrong")
	}
	if !strings.Contains(sh.out.String(), "your access was removed") {
		t.Errorf("output: %q", sh.out)
	}
	eventually(t, "history", func() bool {
		h := e.history(t)
		return len(h) == 1 && h[0].Reason == reasonRemoved && h[0].EndedBy == "olivia"
	})
	logins := e.device.Logins()
	again := e.shell(t)
	again.wait(t, 5*time.Second)
	if !strings.Contains(again.out.String(), "no active access") || e.device.Logins() != logins {
		t.Errorf("connected again: %q", again.out)
	}
}

func TestDatabaseTroubleMeansNoSession(t *testing.T) {
	t.Parallel()
	for _, table := range []string{"sessions", "grants"} {
		t.Run(table, func(t *testing.T) {
			t.Parallel()
			e := start(t, time.Minute, nil)
			storetest.Exec(t, e.dbURL, "ALTER TABLE "+table+" RENAME TO gone")
			sh := e.shell(t)
			if err := sh.wait(t, 5*time.Second); err == nil {
				t.Error("the session succeeded")
			}
			if strings.Contains(sh.out.String(), "router1>") {
				t.Error("the engineer reached the device")
			}
		})
	}
}
