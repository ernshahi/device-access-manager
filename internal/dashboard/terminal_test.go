package dashboard

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/coder/websocket"

	"device-access-manager/internal/store"
)

func TestTerminal(t *testing.T) {
	t.Parallel()
	s := newServer(t)
	hash := s.dir.PasswordHash("alice")
	for _, name := range []string{"alice", "olivia"} { // the token is the name
		if err := s.db.StartWebSession(t.Context(), name, name, store.Credential{PasswordHash: hash}, signInLasts); err != nil {
			t.Fatal(err)
		}
	}
	hs := httptest.NewServer(s.Handler())
	defer hs.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	open := func(token, origin string) (*websocket.Conn, int) {
		h := http.Header{"Origin": {origin}}
		if token != "" {
			h.Set("Cookie", cookieName+"="+token)
		}
		ws, r, err := websocket.Dial(ctx, hs.URL+"/api/terminal/router1", &websocket.DialOptions{HTTPHeader: h})
		if r == nil {
			t.Fatal(err)
		}
		return ws, r.StatusCode
	}
	for name, c := range map[string]struct {
		token, origin string
		code          int
	}{
		"not signed in":              {"", hs.URL, http.StatusUnauthorized},
		"not an engineer":            {"olivia", hs.URL, http.StatusForbidden},
		"another website":            {"alice", "https://evil.example", http.StatusForbidden},
		"another program's web page": {"alice", "http://127.0.0.1:1", http.StatusForbidden},
	} {
		if _, code := open(c.token, c.origin); code != c.code {
			t.Errorf("%s: got %d", name, code)
		}
	}

	ws, _ := open("alice", hs.URL)
	defer ws.CloseNow()
	say := func(kind websocket.MessageType, text string) {
		if err := ws.Write(ctx, kind, []byte(text)); err != nil {
			t.Fatal(err)
		}
	}
	want := func(text string) {
		t.Helper()
		if _, b, err := ws.Read(ctx); err != nil || string(b) != text {
			t.Fatalf("got %q, %v; want %q", b, err, text)
		}
	}
	say(websocket.MessageText, `{"cols":100,"rows":30}`)
	want("alice router1 true 100 30\n")
	say(websocket.MessageBinary, "show version\r")
	want("show version\r")
	say(websocket.MessageText, `{"cols":120,"rows":40}`)
	want("120 40\n")
	if _, _, err := ws.Read(ctx); websocket.CloseStatus(err) != websocket.StatusNormalClosure {
		t.Errorf("got %v", err)
	}
}
