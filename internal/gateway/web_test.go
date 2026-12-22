package gateway

import (
	"io"
	"strings"
	"testing"
	"time"

	"device-access-manager/internal/store"
	"device-access-manager/internal/storetest"
)

// webShell is a terminal in the web app.
type webShell struct {
	in      *io.PipeWriter
	out     *safeBuffer
	resized chan Size
	left    chan struct{}
	done    chan struct{}
}

// web signs alice in to the web app with a token, and connects.
func (e *env) web(t *testing.T, token string) *webShell {
	t.Helper()
	storetest.Exec(t, e.dbURL, `UPDATE users SET password_hash = 'h' WHERE name = 'alice'`)
	if err := e.db.StartWebSession(t.Context(), token, "alice", store.Credential{PasswordHash: "h"}, time.Hour); err != nil {
		t.Fatal(err)
	}
	return e.connect("alice", "router1", token)
}

func (e *env) connect(user, device, token string) *webShell {
	r, w := io.Pipe()
	sh := &webShell{in: w, out: &safeBuffer{}, resized: make(chan Size, 1), left: make(chan struct{}), done: make(chan struct{})}
	screen := Screen{ReadWriter: struct {
		io.Reader
		io.Writer
	}{r, sh.out}, Resized: sh.resized, Left: sh.left}
	go func() {
		defer close(sh.done)
		e.g.Connect(user, device, "127.0.0.1:9", store.SignInOf(token), Size{100, 30}, screen)
		r.Close()
	}()
	return sh
}

func (s *webShell) wait(t *testing.T) {
	t.Helper()
	select {
	case <-s.done:
	case <-time.After(6 * time.Second):
		t.Fatalf("the session did not end; output: %q", s.out)
	}
}

func (e *env) lastReason(t *testing.T) string {
	t.Helper()
	h, err := e.db.PastSessions(t.Context(), store.Filter{}, 1)
	if err != nil || len(h) != 1 {
		t.Fatalf("got %+v, %v", h, err)
	}
	return h[0].Reason
}

func (e *env) connected(t *testing.T) {
	t.Helper()
	eventually(t, "an open session", func() bool { return len(e.live()) == 1 })
}

func TestWebSessionIsRelayedAndRecorded(t *testing.T) {
	t.Parallel()
	e := start(t, time.Minute, nil)
	sh := e.web(t, "token")
	e.connected(t)
	if from := e.live()[0].From; from != "127.0.0.1:9 (web app)" {
		t.Errorf("from %q", from)
	}
	io.WriteString(sh.in, "show version\r")
	eventually(t, "command output", func() bool { return strings.Contains(sh.out.String(), "uptime is") })
	sh.resized <- Size{120, 40}
	eventually(t, "resize in the recording", func() bool { return strings.Contains(e.recordings(t), `"r","120x40"`) })
	if r := e.recordings(t); !strings.Contains(r, "show version") || strings.Contains(sh.out.String()+r+e.logs.String(), devicePassword) {
		t.Error("the recording is wrong, or the device password was shown")
	}

	// It does not depend on the SSH key.
	storetest.Exec(t, e.dbURL, `UPDATE users SET authorized_key = '' WHERE name = 'alice'`)
	time.Sleep(1500 * time.Millisecond)
	if len(e.live()) != 1 {
		t.Fatal("the session ended with the SSH key")
	}
	io.WriteString(sh.in, "exit\r")
	sh.wait(t)
	if r := e.lastReason(t); r != reasonDone {
		t.Errorf("reason %q", r)
	}
}

func TestWebSessionNeedsAccess(t *testing.T) {
	t.Parallel()
	e := start(t, 0, nil)
	for _, sh := range []*webShell{e.web(t, "token"), e.connect("alice", "router9", "token"), e.connect("mallory", "router1", "token")} {
		sh.wait(t)
		if !strings.Contains(sh.out.String(), "You have no active access to this device.") {
			t.Errorf("got %q", sh.out)
		}
	}
	if e.recordings(t) != "" {
		t.Error("something was recorded")
	}
}

func TestWebSessionEnds(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		access time.Duration
		end    func(*testing.T, *env, *webShell)
		reason string
	}{
		"signed out": {time.Minute, func(t *testing.T, e *env, _ *webShell) {
			if err := e.db.EndWebSession(t.Context(), "token"); err != nil {
				t.Error(err)
			}
		}, reasonSignedOut},
		"sign-in ran out": {time.Minute, func(t *testing.T, e *env, _ *webShell) {
			storetest.Exec(t, e.dbURL, `UPDATE web_sessions SET ends_at = now()`)
		}, reasonSignedOut},
		"browser closed":  {time.Minute, func(_ *testing.T, _ *env, sh *webShell) { close(sh.left) }, reasonLeft},
		"access ran out":  {2 * time.Second, func(*testing.T, *env, *webShell) {}, reasonExpired},
		"by an operator":  {time.Minute, func(_ *testing.T, e *env, _ *webShell) { e.end(e.live()[0].ID, "olivia") }, reasonOperator},
		"gateway stopped": {time.Minute, func(_ *testing.T, e *env, _ *webShell) { e.stop() }, reasonStopped},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := start(t, c.access, nil)
			sh := e.web(t, "token")
			e.connected(t)
			c.end(t, e, sh)
			sh.wait(t)
			if r := e.lastReason(t); r != c.reason {
				t.Errorf("reason %q", r)
			}
			if name == "gateway stopped" {
				again := e.connect("alice", "router1", "token")
				again.wait(t)
				if !strings.Contains(again.out.String(), "stopping") {
					t.Errorf("got %q", again.out)
				}
			}
		})
	}
}
