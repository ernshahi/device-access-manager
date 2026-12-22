package dashboard

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"device-access-manager/internal/store"
	"device-access-manager/internal/storetest"
)

func TestPlayRecording(t *testing.T) {
	t.Parallel()
	s := newServer(t)
	olivia, ctx := as(s, "olivia"), context.Background()
	dir := t.TempDir()
	s.cfg.RecordingsDir = filepath.Join(dir, "recordings")
	if err := os.Mkdir(s.cfg.RecordingsDir, 0o700); err != nil {
		t.Fatal(err)
	}
	file := func(path, text string) {
		if err := os.WriteFile(filepath.Join(dir, path), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	file("recordings/a.cast", "what happened")
	file("recordings/unknown.cast", "not in the database")
	file("recordings/live.cast", "still going on")
	file("secret", "outside the folder")
	storetest.Grant(t, s.db, "alice", "router1", 30)
	g, err := s.db.ActiveGrant(ctx, "alice", "router1")
	if err != nil {
		t.Fatal(err)
	}
	// "../secret" can never get into the database. If it did, it must not work.
	for _, name := range []string{"a.cast", "live.cast", "gone.cast", "../secret"} {
		if err := s.db.StartSession(ctx, store.Session{GrantID: g.ID, User: "alice", Device: "router1", Started: time.Now(), AccessEnds: g.Ends, Recording: name}); err != nil {
			t.Fatal(err)
		}
		if name == "live.cast" {
			continue
		}
		if err := s.db.EndSession(ctx, name, time.Now(), "finished", ""); err != nil {
			t.Fatal(err)
		}
	}

	w := do(s, "GET", "/api/recordings/a.cast", nil, olivia)
	if w.Code != http.StatusOK || w.Body.String() != "what happened" {
		t.Errorf("got %d %s", w.Code, w.Body)
	}
	for _, name := range []string{"unknown.cast", "live.cast", "gone.cast"} {
		expect(t, name, do(s, "GET", "/api/recordings/"+name, nil, olivia), http.StatusNotFound)
	}
	if w := do(s, "GET", "/api/recordings/..%2Fsecret", nil, olivia); w.Code == http.StatusOK {
		t.Errorf("a file outside the folder was sent: %s", w.Body)
	}
	expect(t, "as engineer", do(s, "GET", "/api/recordings/a.cast", nil, as(s, "alice")), http.StatusForbidden)
	s.maxPlayed = 5
	expect(t, "too long", do(s, "GET", "/api/recordings/a.cast", nil, olivia), http.StatusRequestEntityTooLarge)
}
