// Package store keeps people, teams, devices, requests, grants and sessions in PostgreSQL.
package store

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"net"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Limits on what can be asked for.
const (
	MaxMinutes   = 480
	MaxText      = 500 // characters in a reason or note
	PendingLasts = 24 * time.Hour
)

// Problems that the person can be told about.
var (
	ErrOwnRequest = errors.New("you cannot decide on your own request")
	ErrNotPending = errors.New("this request is no longer waiting for a decision")
	ErrDuplicate  = errors.New("you already have a request waiting for this device")
	ErrNoAccess   = errors.New("there is no active access to remove")
	ErrTurnedOff  = errors.New("the person or the device was turned off")
)

// Request is an engineer asking to use a device.
type Request struct {
	ID        int64      `json:"id"`
	Requester string     `json:"requester"`
	Device    string     `json:"device"`
	Minutes   int        `json:"minutes"`
	Reason    string     `json:"reason"`
	Created   time.Time  `json:"created"`
	Status    string     `json:"status"` // pending, unanswered, denied, cancelled, active, ended or removed
	DecidedBy string     `json:"decided_by,omitempty"`
	Note      string     `json:"note,omitempty"`
	Ends      *time.Time `json:"ends,omitempty"` // when the access ends, once approved
	RemovedBy string     `json:"removed_by,omitempty"`
}

// Given is access that was given at some time, whether or not it has ended.
type Given struct {
	Request
	At    time.Time `json:"at"`
	Times int       `json:"times"` // how often this person was given this device in all
}

// Grant is approved access to a device for a limited time.
type Grant struct {
	ID         int64     `json:"id"`
	User       string    `json:"user"`
	Device     string    `json:"device"`
	Ends       time.Time `json:"ends"`
	ApprovedBy string    `json:"approved_by"`
	Reason     string    `json:"reason"`
}

// Session is an engineer connected to a device.
type Session struct {
	ID         uint64    `json:"id"` // only for live sessions
	GrantID    int64     `json:"-"`
	User       string    `json:"user"`
	Device     string    `json:"device"`
	Vendor     string    `json:"vendor"`
	Site       string    `json:"site"`
	From       string    `json:"from"`
	Started    time.Time `json:"started"`
	AccessEnds time.Time `json:"access_ends"`
	Recording  string    `json:"recording"` // file name, unique
}

// PastSession is a session that has ended.
type PastSession struct {
	Session
	Ended   *time.Time `json:"ended,omitempty"` // nil if the gateway stopped before it could tell
	Reason  string     `json:"reason"`
	EndedBy string     `json:"ended_by,omitempty"` // who ended it, if someone did
}

// Problems for the gateway itself.
var (
	ErrOtherGateway = errors.New("another gateway is using this database")
	ErrNoSession    = errors.New("the session was not found")
)

// Store is a connection to the database.
type Store struct {
	db *pgxpool.Pool

	mu   sync.Mutex
	only *pgx.Conn // holds the lock that keeps other gateways out
}

//go:embed schema.sql
var schema string

// migrations are applied in order. Never change one that has been released;
// add another.
var migrations = []string{schema, directorySchema, adminSchema, devicesSchema, teamAdminsSchema}

// Open connects and brings the tables up to date.
func Open(ctx context.Context, url string) (*Store, error) {
	if url == "" { // the driver would look for one elsewhere
		return nil, errors.New("the address of the database is missing; set DATABASE_URL in .env")
	}
	conf, err := pgxpool.ParseConfig(url)
	if err != nil {
		return nil, fmt.Errorf("database: %w", err)
	}
	if err := checkEncrypted(&conf.ConnConfig.Config); err != nil {
		return nil, fmt.Errorf("database: %w", err)
	}
	db, err := pgxpool.NewWithConfig(ctx, conf)
	if err != nil {
		return nil, fmt.Errorf("database: %w", err)
	}
	if err := migrate(ctx, db); err != nil {
		db.Close()
		return nil, fmt.Errorf("database: %w", err)
	}
	return &Store{db: db}, nil
}

// checkEncrypted refuses to talk to another computer unless the connection is
// encrypted and the database proves who it is. The driver may try several
// addresses, or the same one without encryption, so all of them count.
func checkEncrypted(c *pgconn.Config) error {
	check := func(host string, safe bool) error {
		ip := net.ParseIP(host)
		if strings.HasPrefix(host, "/") || host == "localhost" || ip != nil && ip.IsLoopback() || safe {
			return nil
		}
		return fmt.Errorf("%s is another computer, so add sslmode=verify-full to the address of the database", host)
	}
	if err := check(c.Host, c.TLSConfig != nil && !c.TLSConfig.InsecureSkipVerify); err != nil {
		return err
	}
	for _, f := range c.Fallbacks {
		if err := check(f.Host, f.TLSConfig != nil && !f.TLSConfig.InsecureSkipVerify); err != nil {
			return err
		}
	}
	return nil
}

// Close closes the connections.
func (s *Store) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.only != nil {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		s.only.Close(ctx)
		s.only = nil
	}
	s.db.Close()
}

// OnlyGateway makes sure that no other gateway uses the database until Close.
// The lock belongs to one connection, so call this again from time to time: if
// the connection was lost, it takes the lock again.
func (s *Store) OnlyGateway(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.only != nil {
		if s.only.Ping(ctx) == nil {
			return nil
		}
		s.only.Close(ctx)
		s.only = nil
	}
	c, err := s.db.Acquire(ctx)
	if err != nil {
		return err
	}
	var got bool
	// A gateway that stopped a moment ago may still hold the lock.
	for range 10 {
		if err = c.QueryRow(ctx, `SELECT pg_try_advisory_lock(724004)`).Scan(&got); err != nil || got {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if err == nil && !got {
		err = ErrOtherGateway
	}
	if err != nil {
		c.Release()
		return err
	}
	s.only = c.Hijack()
	return nil
}

func migrate(ctx context.Context, db *pgxpool.Pool) error {
	return pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		// The lock keeps two programs from doing this at the same time.
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(724001)`); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `CREATE TABLE IF NOT EXISTS schema_version (version int NOT NULL)`); err != nil {
			return err
		}
		var done int
		if err := tx.QueryRow(ctx, `SELECT coalesce(max(version), 0) FROM schema_version`).Scan(&done); err != nil {
			return err
		}
		if done > len(migrations) {
			return fmt.Errorf("the tables are from a newer version of this program")
		}
		for i := done; i < len(migrations); i++ {
			if _, err := tx.Exec(ctx, migrations[i]); err != nil {
				return fmt.Errorf("migration %d: %w", i+1, err)
			}
			if _, err := tx.Exec(ctx, `INSERT INTO schema_version VALUES ($1)`, i+1); err != nil {
				return err
			}
		}
		return nil
	})
}

const waiting = `status = 'pending' AND created_at > now() - interval '24 hours'` // PendingLasts

// CreateRequest asks for access. The caller checks the person and the device.
func (s *Store) CreateRequest(ctx context.Context, user, device string, minutes int, reason string) error {
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		// One at a time for each person, so that two quick clicks make one request.
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(724002, hashtext($1))`, user); err != nil {
			return err
		}
		if err := lockInUse(ctx, tx, user, device); err != nil {
			return err
		}
		var exists bool
		err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM requests WHERE requester = $1 AND device = $2 AND `+waiting+`)`, user, device).Scan(&exists)
		if err != nil {
			return err
		}
		if exists {
			return ErrDuplicate
		}
		_, err = tx.Exec(ctx, `INSERT INTO requests (requester, device, minutes, reason) VALUES ($1, $2, $3, $4)`, user, device, minutes, reason)
		return err
	})
}

// lockInUse refuses if the person or the device is turned off, and makes turning
// them off wait for the end of the transaction, so that it finds what this one
// adds. The rows are taken in the same order as when turning off.
func lockInUse(ctx context.Context, tx pgx.Tx, user, device string) error {
	for _, q := range [][2]string{
		{`SELECT turned_off_at IS NOT NULL FROM users WHERE name = $1 FOR SHARE`, user},
		{`SELECT turned_off_at IS NOT NULL FROM devices WHERE name = $1 FOR SHARE`, device},
	} {
		var off bool
		if err := tx.QueryRow(ctx, q[0], q[1]).Scan(&off); err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if off {
			return ErrTurnedOff
		}
	}
	return nil
}

// CancelRequest withdraws the person's own request.
func (s *Store) CancelRequest(ctx context.Context, id int64, user string) error {
	return changed(s.db.Exec(ctx, `UPDATE requests SET status = 'cancelled', decided_at = now()
		WHERE id = $1 AND requester = $2 AND `+waiting, id, user))(ErrNotPending)
}

// RequestedDevice returns the device a request is for. It never changes.
func (s *Store) RequestedDevice(ctx context.Context, id int64) (device string, err error) {
	err = s.db.QueryRow(ctx, `SELECT device FROM requests WHERE id = $1`, id).Scan(&device)
	if errors.Is(err, pgx.ErrNoRows) {
		err = ErrNotPending
	}
	return device, err
}

// Approve gives the access asked for, starting now.
func (s *Store) Approve(ctx context.Context, id int64, by string) error {
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		var user, device string // these never change
		err := tx.QueryRow(ctx, `SELECT requester, device FROM requests WHERE id = $1`, id).Scan(&user, &device)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotPending
		}
		if err != nil {
			return err
		}
		if err := lockInUse(ctx, tx, user, device); err != nil {
			return err
		}
		if err := decide(ctx, tx, id, by, "approved", ""); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `INSERT INTO grants (request_id, username, device, starts_at, ends_at)
			SELECT id, requester, device, now(), now() + make_interval(mins => minutes) FROM requests WHERE id = $1`, id)
		return err
	})
}

// Deny refuses a request, with an optional note to the requester.
func (s *Store) Deny(ctx context.Context, id int64, by, note string) error {
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error { return decide(ctx, tx, id, by, "denied", note) })
}

func decide(ctx context.Context, tx pgx.Tx, id int64, by, status, note string) error {
	var own bool
	err := tx.QueryRow(ctx, `SELECT requester = $2 FROM requests WHERE id = $1 AND `+waiting+` FOR UPDATE`, id, by).Scan(&own)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotPending
	}
	if err != nil {
		return err
	}
	if own {
		return ErrOwnRequest
	}
	_, err = tx.Exec(ctx, `UPDATE requests SET status = $2, decided_by = $3, decided_at = now(), note = $4 WHERE id = $1`, id, status, by, note)
	return err
}

const requestColumns = `r.id, r.requester, r.device, r.minutes, r.reason, r.created_at,
	CASE WHEN r.status = 'pending' AND r.created_at <= now() - interval '24 hours' THEN 'unanswered'
	     WHEN r.status <> 'approved' THEN r.status
	     WHEN g.removed_at IS NOT NULL THEN 'removed'
	     WHEN g.ends_at <= now() THEN 'ended'
	     ELSE 'active' END,
	coalesce(r.decided_by, ''), r.note, g.ends_at, coalesce(g.removed_by, '')`

const selectRequests = `SELECT ` + requestColumns + ` FROM requests r LEFT JOIN grants g ON g.request_id = r.id `

// MyRequests returns the person's latest requests, newest first.
func (s *Store) MyRequests(ctx context.Context, user string) ([]Request, error) {
	return s.requests(ctx, selectRequests+`WHERE r.requester = $1 ORDER BY r.id DESC LIMIT 50`, user)
}

// PendingRequests returns what is waiting for a decision, oldest first: for all
// devices, or for those that one of the teams owns.
func (s *Store) PendingRequests(ctx context.Context, all bool, teams []string) ([]Request, error) {
	return s.requests(ctx, selectRequests+`WHERE r.status = 'pending' AND r.created_at > now() - interval '24 hours'
		AND ($1 OR r.device IN (SELECT name FROM devices WHERE owner = ANY ($2))) ORDER BY r.id LIMIT 200`, all, teams)
}

func (s *Store) requests(ctx context.Context, sql string, args ...any) ([]Request, error) {
	rows, err := s.db.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	return collect(rows, func(r pgx.CollectableRow) (q Request, err error) {
		err = r.Scan(q.fields()...)
		return q, err
	})
}

// fields matches requestColumns.
func (q *Request) fields() []any {
	return []any{&q.ID, &q.Requester, &q.Device, &q.Minutes, &q.Reason, &q.Created, &q.Status, &q.DecidedBy, &q.Note, &q.Ends, &q.RemovedBy}
}

// GivenAccess returns the latest access that was given, newest first.
func (s *Store) GivenAccess(ctx context.Context, f Filter, limit int) ([]Given, error) {
	rows, err := s.db.Query(ctx, `SELECT `+requestColumns+`, g.starts_at,
		(SELECT count(*) FROM grants o WHERE o.username = g.username AND o.device = g.device)
		FROM grants g JOIN requests r ON r.id = g.request_id
		WHERE ($1 = '' OR g.username = $1) AND ($2 = '' OR g.device = $2) ORDER BY g.id DESC LIMIT $3`, f.User, f.Device, limit)
	if err != nil {
		return nil, err
	}
	return collect(rows, func(r pgx.CollectableRow) (v Given, err error) {
		err = r.Scan(append(v.fields(), &v.At, &v.Times)...)
		return v, err
	})
}

const selectGrants = `SELECT g.id, g.username, g.device, g.ends_at, r.decided_by, r.reason
	FROM grants g JOIN requests r ON r.id = g.request_id WHERE g.removed_at IS NULL AND g.ends_at > now() `

// Filter limits a list to one person, one device or both.
type Filter struct{ User, Device string }

// ActiveGrants returns access that can be used now, ending soonest first.
func (s *Store) ActiveGrants(ctx context.Context, f Filter) ([]Grant, error) {
	rows, err := s.db.Query(ctx, selectGrants+`AND ($1 = '' OR g.username = $1) AND ($2 = '' OR g.device = $2) ORDER BY g.ends_at, g.id LIMIT 500`, f.User, f.Device)
	if err != nil {
		return nil, err
	}
	return collect(rows, scanGrant)
}

// PeopleWithAccess counts the people who can use each device now. Devices that
// nobody can use are left out.
func (s *Store) PeopleWithAccess(ctx context.Context) (map[string]int, error) {
	rows, err := s.db.Query(ctx, `SELECT device, count(DISTINCT username) FROM grants WHERE removed_at IS NULL AND ends_at > now() GROUP BY device`)
	if err != nil {
		return nil, err
	}
	out := map[string]int{}
	var device string
	var n int
	_, err = pgx.ForEachRow(rows, []any{&device, &n}, func() error { out[device] = n; return nil })
	return out, err
}

// ActiveGrant returns the person's access to the device, or nil if they have
// none now. If there are several, it is the one that lasts longest.
func (s *Store) ActiveGrant(ctx context.Context, user, device string) (*Grant, error) {
	rows, err := s.db.Query(ctx, selectGrants+`AND g.username = $1 AND g.device = $2 ORDER BY g.ends_at DESC LIMIT 1`, user, device)
	if err != nil {
		return nil, err
	}
	g, err := pgx.CollectExactlyOneRow(rows, scanGrant)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return &g, err
}

func scanGrant(r pgx.CollectableRow) (g Grant, err error) {
	err = r.Scan(&g.ID, &g.User, &g.Device, &g.Ends, &g.ApprovedBy, &g.Reason)
	return g, err
}

// RemoveAccess takes away all of the person's access to the device now.
func (s *Store) RemoveAccess(ctx context.Context, user, device, by string) error {
	return changed(s.db.Exec(ctx, `UPDATE grants SET removed_at = now(), removed_by = $3
		WHERE username = $1 AND device = $2 AND removed_at IS NULL AND ends_at > now()`, user, device, by))(ErrNoAccess)
}

// Removed reports which of the grants were taken away, and by whom.
func (s *Store) Removed(ctx context.Context, grants []int64) (map[int64]string, error) {
	rows, err := s.db.Query(ctx, `SELECT id, removed_by FROM grants WHERE id = ANY($1) AND removed_at IS NOT NULL`, grants)
	if err != nil {
		return nil, err
	}
	out := map[int64]string{}
	var id int64
	var by string
	_, err = pgx.ForEachRow(rows, []any{&id, &by}, func() error { out[id] = by; return nil })
	return out, err
}

// StartSession records that a session is starting.
func (s *Store) StartSession(ctx context.Context, v Session) error {
	_, err := s.db.Exec(ctx, `INSERT INTO sessions (recording, grant_id, username, device, vendor, site, from_addr, started_at, access_ends)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)`,
		v.Recording, v.GrantID, v.User, v.Device, v.Vendor, v.Site, v.From, v.Started, v.AccessEnds)
	return err
}

// EndSession records when and why a session ended.
func (s *Store) EndSession(ctx context.Context, recording string, ended time.Time, reason, by string) error {
	return changed(s.db.Exec(ctx, `UPDATE sessions SET ended_at = $2, reason = $3, ended_by = $4 WHERE recording = $1`,
		recording, ended, reason, by))(ErrNoSession)
}

// CloseLeftovers gives a reason to sessions that never got an end, because the
// gateway was cut off. Call OnlyGateway first: the sessions of another gateway may still be open.
func (s *Store) CloseLeftovers(ctx context.Context, reason string) error {
	_, err := s.db.Exec(ctx, `UPDATE sessions SET reason = $1 WHERE reason IS NULL`, reason)
	return err
}

const selectPast = `SELECT recording, grant_id, username, device, vendor, site, from_addr, started_at, access_ends, ended_at, reason, ended_by
	FROM sessions WHERE reason IS NOT NULL`

// PastSession returns the ended session with this recording, or nil.
func (s *Store) PastSession(ctx context.Context, recording string) (*PastSession, error) {
	rows, err := s.db.Query(ctx, selectPast+` AND recording = $1`, recording)
	if err != nil {
		return nil, err
	}
	past, err := collect(rows, scanPast)
	if err != nil || len(past) == 0 {
		return nil, err
	}
	return &past[0], nil
}

// PastSessions returns the latest ended sessions, newest first.
func (s *Store) PastSessions(ctx context.Context, f Filter, limit int) ([]PastSession, error) {
	rows, err := s.db.Query(ctx, selectPast+` AND ($1 = '' OR username = $1) AND ($2 = '' OR device = $2)
		ORDER BY coalesce(ended_at, started_at) DESC LIMIT $3`, f.User, f.Device, limit)
	if err != nil {
		return nil, err
	}
	return collect(rows, scanPast)
}

func scanPast(r pgx.CollectableRow) (p PastSession, err error) {
	err = r.Scan(&p.Recording, &p.GrantID, &p.User, &p.Device, &p.Vendor, &p.Site, &p.From, &p.Started, &p.AccessEnds, &p.Ended, &p.Reason, &p.EndedBy)
	return p, err
}

// collect returns an empty list rather than nil, which JSON shows as [].
func collect[T any](rows pgx.Rows, f pgx.RowToFunc[T]) ([]T, error) {
	return pgx.AppendRows([]T{}, rows, f)
}

// changed turns "no row was changed" into the given problem.
func changed(tag pgconn.CommandTag, err error) func(none error) error {
	return func(none error) error {
		if err == nil && tag.RowsAffected() == 0 {
			return none
		}
		return err
	}
}
