// Package storetest gives each test its own empty database.
package storetest

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/jackc/pgx/v5"

	"device-access-manager/internal/localpg"
	"device-access-manager/internal/store"
)

var (
	server *localpg.Server
	count  atomic.Int64
)

// Main runs a package's tests with a temporary PostgreSQL. Call it from TestMain.
func Main(m *testing.M) {
	dir, err := os.MkdirTemp("", "damtest")
	if err == nil {
		server, err = localpg.Start(filepath.Join(dir, "db"), "fsync=off", "max_connections=300")
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "the tests need PostgreSQL:", err)
		os.Exit(1)
	}
	code := m.Run()
	server.Stop()
	os.RemoveAll(dir)
	os.Exit(code)
}

// New returns a store on a new database, and its address.
func New(t *testing.T) (*store.Store, string) {
	t.Helper()
	ctx := context.Background()
	admin, err := pgx.Connect(ctx, server.URL("postgres"))
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close(ctx)
	name := fmt.Sprintf("t%d", count.Add(1))
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+name); err != nil {
		t.Fatal(err)
	}
	s, err := store.Open(ctx, server.URL(name))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	return s, server.URL(name)
}

// Grant gives the person access to the device, as if approved by "paul".
func Grant(t *testing.T, s *store.Store, user, device string, minutes int) {
	t.Helper()
	ctx := context.Background()
	if err := s.CreateRequest(ctx, user, device, minutes, "test"); err != nil {
		t.Fatal(err)
	}
	pending, err := s.PendingRequests(ctx, true, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range pending {
		if r.Requester == user && r.Device == device {
			if err := s.Approve(ctx, r.ID, "paul"); err != nil {
				t.Fatal(err)
			}
		}
	}
}

// Exec changes the database directly, to set up what would take time.
func Exec(t *testing.T, url, sql string) {
	t.Helper()
	if err := TryExec(url, sql); err != nil {
		t.Fatal(err)
	}
}

// TryExec is Exec for something that may be refused.
func TryExec(url, sql string) error {
	ctx := context.Background()
	c, err := pgx.Connect(ctx, url)
	if err != nil {
		return err
	}
	defer c.Close(ctx)
	_, err = c.Exec(ctx, sql)
	return err
}
