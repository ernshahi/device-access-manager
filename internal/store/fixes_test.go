package store_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"device-access-manager/internal/store"
	"device-access-manager/internal/storetest"
)

func TestReplacedCredentialsDoNotSignIn(t *testing.T) {
	t.Parallel()
	s, url := withAdmins(t)
	start := func(token string, c store.Credential) error {
		return s.StartWebSession(ctx, token, "paul", c, time.Hour)
	}
	hash, company := store.Credential{PasswordHash: "hash"}, store.Credential{CompanyID: "2"}
	in := func(token string) bool {
		t.Helper()
		v, err := s.WebSession(ctx, token)
		if err != nil {
			t.Fatal(err)
		}
		return v != nil
	}
	if start("x", store.Credential{}) == nil {
		t.Error("signed in without a credential")
	}

	// The old password was checked before the reset, and arrives after it.
	want(t, s.ResetPassword(ctx, "ada", "paul", "temporary", time.Hour), nil)
	want(t, start("x", hash), store.ErrNotFound)
	want(t, start("x", store.Credential{PasswordHash: "temporary"}), nil)
	if v, _ := s.WebSession(ctx, "x"); v == nil || !v.MustChange {
		t.Errorf("got %+v", v)
	}
	storetest.Exec(t, url, `UPDATE users SET password_expires_at = now() WHERE name = 'paul'`)
	want(t, start("y", store.Credential{PasswordHash: "temporary"}), store.ErrNotFound)

	// Another company account.
	want(t, start("c", company), nil)
	p := getPerson(t, s, "paul")
	before := store.PersonDetails{Roles: p.Roles, Teams: p.Teams, CompanyID: "2"}
	after := before
	after.CompanyID = "3"
	want(t, s.ChangePerson(ctx, "ada", "paul", before, after), nil)
	if in("c") {
		t.Error("still signed in with the company account that was replaced")
	}
	want(t, start("c", company), store.ErrNotFound)

	// An import that replaces the password. Others stay signed in.
	d := exampleDirectory()
	want(t, s.Import(ctx, d, true), nil)
	want(t, start("p", hash), nil)
	want(t, s.StartWebSession(ctx, "alice", "alice", store.Credential{CompanyID: "1"}, time.Hour), nil)
	d.Users[1].PasswordHash = "new"
	want(t, s.Import(ctx, d, true), nil)
	if in("p") || !in("alice") {
		t.Error("the import signed out the wrong person")
	}
}

func TestOldFormsAreRefused(t *testing.T) {
	t.Parallel()
	s, _ := withAdmins(t)
	p := getPerson(t, s, "paul")
	seen := store.PersonDetails{Roles: p.Roles, Teams: p.Teams, CompanyID: p.CompanyID}
	less := store.PersonDetails{Roles: []store.Role{store.RoleOperator}, Teams: p.Teams, CompanyID: p.CompanyID}
	want(t, s.ChangePerson(ctx, "ada", "paul", seen, less), nil)
	want(t, s.ChangePerson(ctx, "adam", "paul", seen, seen), store.ErrStale)
	if p := getPerson(t, s, "paul"); len(p.Roles) != 1 {
		t.Errorf("the role came back: %v", p.Roles)
	}
	want(t, s.ChangeTeam(ctx, "adam", "All", "Everything", false, true), store.ErrStale)
}

// An approval that is under way when the person is turned off must not leave
// access behind.
func TestTurningOffDuringAnApproval(t *testing.T) {
	t.Parallel()
	s, url := withAdmins(t)
	id := ask(t, s, "alice", "router1")
	// Holds up the approval after it has taken the person's row.
	c, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close(ctx)
	tx, _ := c.Begin(ctx)
	if _, err := tx.Exec(ctx, `SELECT 1 FROM requests FOR UPDATE`); err != nil {
		t.Fatal(err)
	}
	waiting := func(n int) {
		t.Helper()
		for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
			var got int
			if tx.QueryRow(ctx, `SELECT count(*) FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock'`).Scan(&got); got == n {
				return
			}
			tx.Exec(ctx, `SELECT pg_stat_clear_snapshot()`)
		}
		t.Fatalf("not %d waiting", n)
	}
	approved, off := make(chan error, 1), make(chan error, 1)
	go func() { approved <- s.Approve(ctx, id, "paul") }()
	waiting(1)
	go func() { off <- s.TurnOff(ctx, "ada", "alice") }()
	waiting(2)
	tx.Rollback(ctx)
	want(t, <-approved, nil)
	want(t, <-off, nil)
	if hasAccess(t, s, "alice", "router1") {
		t.Error("access was left behind")
	}
	want(t, s.CreateRequest(ctx, "alice", "router2", 30, "x"), store.ErrTurnedOff)
}

func TestLongListsAreNotCutBeforeTheyAreFiltered(t *testing.T) {
	t.Parallel()
	s, url := withAdmins(t)
	storetest.Exec(t, url, `INSERT INTO requests (requester, device, minutes, reason) SELECT 'e' || i, 'router2', 30, 'x' FROM generate_series(1, 250) i`)
	ask(t, s, "alice", "router1")
	if p, err := s.PendingRequests(ctx, false, []string{"North"}); err != nil || len(p) != 1 || p[0].Device != "router1" {
		t.Errorf("%v, %d requests", err, len(p))
	}
	if p, err := s.PendingRequests(ctx, false, nil); err != nil || len(p) != 0 {
		t.Errorf("%v, %d requests without a team", err, len(p))
	}
	storetest.Exec(t, url, `WITH r AS (INSERT INTO requests (requester, device, minutes, reason, status, decided_by)
		SELECT 'g' || i, 'router2', 30, 'x', 'approved', 'paul' FROM generate_series(1, 600) i RETURNING id, requester, device)
		INSERT INTO grants (request_id, username, device, starts_at, ends_at) SELECT id, requester, device, now(), now() + interval '1 hour' FROM r`)
	if n, err := s.PeopleWithAccess(ctx); err != nil || n["router2"] != 600 || len(n) != 1 {
		t.Errorf("%v, %v", err, n)
	}
}

func TestDatabaseMustBeNamed(t *testing.T) {
	// The driver must not choose one, such as from PGHOST.
	if _, err := store.Open(t.Context(), ""); err == nil || !strings.Contains(err.Error(), "DATABASE_URL") {
		t.Errorf("got %v", err)
	}
}

func TestRemoteDatabaseMustBeEncrypted(t *testing.T) {
	t.Parallel()
	short, cancel := context.WithCancel(ctx)
	cancel() // never connect
	const refused = "add sslmode=verify-full"
	for url, ok := range map[string]bool{
		"postgres://u@db.example/dam":                     false,
		"postgres://u@db.example/dam?sslmode=disable":     false,
		"postgres://u@db.example/dam?sslmode=require":     false,
		"postgres://u@db.example/dam?sslmode=verify-full": true,
		"postgres://u@127.0.0.1,db.example/dam":           false,
		"postgres://u@127.0.0.1/dam":                      true,
		"postgres:///dam?host=/tmp":                       true,
	} {
		_, err := store.Open(short, url)
		if err == nil || strings.Contains(err.Error(), refused) == ok {
			t.Errorf("%s: %v", url, err)
		}
	}
}
