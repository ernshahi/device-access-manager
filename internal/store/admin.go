package store

import (
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"golang.org/x/crypto/ssh"
)

//go:embed admin.sql
var adminSchema string

// Problems that the administrator can be told about.
var (
	ErrNotFound     = errors.New("this was not found")
	ErrNotAdmin     = errors.New("only an administrator can do this")
	ErrOwnAccount   = errors.New("another administrator has to do this for your own account")
	ErrNameTaken    = errors.New("this name is already used")
	ErrCompanyTaken = errors.New("someone else has this company account")
	ErrNoTeam       = errors.New("this team does not exist")
	ErrStale        = errors.New("someone else changed this in the meantime")
	ErrSignInAgain  = errors.New("this needs a recent sign-in")
	ErrPassword     = errors.New("the password was changed in the meantime")
)

// Change is something an administrator or an import did.
type Change struct {
	ID      int64     `json:"id"`
	At      time.Time `json:"at"`
	By      string    `json:"by"`
	Action  string    `json:"action"`
	Subject string    `json:"subject"`
	Fields  []Field   `json:"fields"`
}

// Field is what a value was before and after a change.
type Field struct {
	Name string `json:"name"`
	From string `json:"from"`
	To   string `json:"to"`
}

// Person is what an administrator sees of someone: never their password hash.
type Person struct {
	Name            string     `json:"name"`
	Roles           []Role     `json:"roles"`
	Teams           []string   `json:"teams"`
	AuthorizedKey   string     `json:"authorized_key"`
	CompanyID       string     `json:"company_id"`
	HasPassword     bool       `json:"has_password"`
	PasswordExpires *time.Time `json:"password_expires"` // set until they choose their own
	TurnedOff       *time.Time `json:"turned_off"`
}

const selectPeople = `SELECT u.name, u.roles, ARRAY(SELECT m.team FROM team_members m WHERE m.username = u.name ORDER BY m.team) AS teams,
	u.authorized_key, u.company_id, u.password_hash <> '', u.password_expires_at, u.turned_off_at FROM users u `

// FindPeople searches names, roles and teams, and also returns how many match.
// People who are turned off come last.
func (s *Store) FindPeople(ctx context.Context, find string, limit int) (found []Person, total int, err error) {
	const where = `WHERE strpos(lower(u.name || E'\n' || array_to_string(u.roles, E'\n') || E'\n' ||
		array_to_string(ARRAY(SELECT m.team FROM team_members m WHERE m.username = u.name), E'\n')), lower($1)) > 0 `
	if err := s.db.QueryRow(ctx, `SELECT count(*) FROM users u `+where, find).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := s.db.Query(ctx, selectPeople+where+`ORDER BY u.turned_off_at IS NOT NULL, u.name LIMIT $2`, find, limit)
	if err != nil {
		return nil, 0, err
	}
	found, err = collect(rows, pgx.RowToStructByPos[Person])
	return found, total, err
}

// Person returns the named person, also if they are turned off.
func (s *Store) Person(ctx context.Context, name string) (*Person, error) {
	return person(ctx, s.db, name)
}

type querier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

func person(ctx context.Context, q querier, name string) (*Person, error) {
	rows, err := q.Query(ctx, selectPeople+`WHERE u.name = $1`, name)
	if err != nil {
		return nil, err
	}
	p, err := pgx.CollectExactlyOneRow(rows, pgx.RowToStructByPos[Person])
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	return &p, err
}

// asAdmin runs one change at a time, and only for someone who is an
// administrator at that moment.
func (s *Store) asAdmin(ctx context.Context, by string, do func(tx pgx.Tx) error) error {
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		if err := lockDirectory(ctx, tx); err != nil {
			return err
		}
		var admin bool
		err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM users WHERE name = $1 AND 'admin' = ANY (roles) AND turned_off_at IS NULL)`, by).Scan(&admin)
		if err != nil {
			return err
		}
		if !admin {
			return ErrNotAdmin
		}
		return known(do(tx))
	})
}

func lockDirectory(ctx context.Context, tx pgx.Tx) error {
	_, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(724003)`)
	return err
}

// known turns the database's refusals into problems with a name.
func known(err error) error {
	var pg *pgconn.PgError
	if !errors.As(err, &pg) {
		return err
	}
	switch pg.ConstraintName {
	case "users_pkey", "teams_pkey":
		return ErrNameTaken
	case "users_company_id_idx":
		return ErrCompanyTaken
	case "team_members_team_fkey", "devices_owner_fkey":
		return ErrNoTeam
	}
	return err
}

func record(ctx context.Context, tx pgx.Tx, by, action, subject string, fields ...Field) error {
	fields = slices.DeleteFunc(fields, func(f Field) bool { return f.From == f.To })
	b, err := json.Marshal(append([]Field{}, fields...))
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO changes (by, action, subject, fields) VALUES ($1, $2, $3, $4)`, by, action, subject, b)
	return err
}

// Changes returns the latest changes, newest first. An import is one of them.
// With find, they are those of the people, teams and devices whose name contains
// it, and those are also found if an import changed them.
func (s *Store) Changes(ctx context.Context, find string, limit int) ([]Change, error) {
	rows, err := s.db.Query(ctx, `SELECT id, at, by, action, subject, fields FROM changes
		WHERE CASE WHEN $1 = '' THEN part_of IS NULL ELSE strpos(lower(subject), lower($1)) > 0 END ORDER BY id DESC LIMIT $2`, find, limit)
	if err != nil {
		return nil, err
	}
	return collect(rows, pgx.RowToStructByPos[Change])
}

// PersonDetails is what an administrator can set about a person.
type PersonDetails struct {
	Roles         []Role   `json:"roles"`
	Teams         []string `json:"teams"`
	AuthorizedKey string   `json:"authorized_key"`
	CompanyID     string   `json:"company_id"`
}

func (d *PersonDetails) tidy() {
	slices.Sort(d.Roles)
	d.Roles = append([]Role{}, slices.Compact(d.Roles)...)
	slices.Sort(d.Teams)
	d.Teams = append([]string{}, slices.Compact(d.Teams)...)
}

func (d PersonDetails) fields(old PersonDetails) []Field {
	roles := func(d PersonDetails) string {
		out := []string{}
		for _, r := range d.Roles {
			out = append(out, string(r))
		}
		return strings.Join(out, ", ")
	}
	return []Field{
		{"Roles", roles(old), roles(d)},
		{"Teams", strings.Join(old.Teams, ", "), strings.Join(d.Teams, ", ")},
		{"SSH key", fingerprint(old.AuthorizedKey), fingerprint(d.AuthorizedKey)},
		{"Company account", old.CompanyID, d.CompanyID},
	}
}

func fingerprint(key string) string {
	k, _, _, _, err := ssh.ParseAuthorizedKey([]byte(key))
	if err != nil {
		return key
	}
	return ssh.FingerprintSHA256(k)
}

// AddPerson adds someone, with a password that they must replace before it
// expires. An empty hash means that they have no password.
func (s *Store) AddPerson(ctx context.Context, by, name string, d PersonDetails, hash string, expires time.Duration) error {
	d.tidy()
	return s.asAdmin(ctx, by, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO users (name, roles, authorized_key, company_id, password_hash, password_expires_at)
			VALUES ($1, $2, $3, $4, $5, CASE WHEN $5 <> '' THEN now() + $6::interval END)`,
			name, d.Roles, d.AuthorizedKey, d.CompanyID, hash, expires); err != nil {
			return err
		}
		if err := setTeams(ctx, tx, name, d.Teams); err != nil {
			return err
		}
		return record(ctx, tx, by, "person_added", name, d.fields(PersonDetails{})...)
	})
}

func setTeams(ctx context.Context, tx pgx.Tx, name string, teams []string) error {
	// Those that stay are left alone, because the person may be their admin.
	if _, err := tx.Exec(ctx, `DELETE FROM team_members WHERE username = $1 AND team <> ALL ($2::text[])`, name, teams); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `INSERT INTO team_members (team, username) SELECT unnest($2::text[]), $1 ON CONFLICT DO NOTHING`, name, teams)
	return err
}

// ChangePerson changes someone's details. Administrators cannot change their
// own roles, teams or company account. Before is what the administrator saw: if
// it is not true any more, nothing changes, so that nobody's change is undone
// by accident. A new company account signs the person out of the web app.
func (s *Store) ChangePerson(ctx context.Context, by, name string, before, d PersonDetails) error {
	before.tidy()
	d.tidy()
	return s.asAdmin(ctx, by, func(tx pgx.Tx) error {
		p, err := person(ctx, tx, name)
		if err != nil {
			return err
		}
		old := PersonDetails{p.Roles, p.Teams, p.AuthorizedKey, p.CompanyID}
		old.tidy()
		if !slices.Equal(old.Roles, before.Roles) || !slices.Equal(old.Teams, before.Teams) ||
			old.AuthorizedKey != before.AuthorizedKey || old.CompanyID != before.CompanyID {
			return ErrStale
		}
		if by == name && !(slices.Equal(old.Roles, d.Roles) && slices.Equal(old.Teams, d.Teams) && old.CompanyID == d.CompanyID) {
			return ErrOwnAccount
		}
		if _, err := tx.Exec(ctx, `UPDATE users SET roles = $2, authorized_key = $3, company_id = $4 WHERE name = $1`,
			name, d.Roles, d.AuthorizedKey, d.CompanyID); err != nil {
			return err
		}
		if err := setTeams(ctx, tx, name, d.Teams); err != nil {
			return err
		}
		if old.CompanyID != d.CompanyID {
			if _, err := tx.Exec(ctx, `DELETE FROM web_sessions WHERE username = $1`, name); err != nil {
				return err
			}
		}
		return record(ctx, tx, by, "person_changed", name, d.fields(old)...)
	})
}

// ResetPassword gives someone a password that they must replace before it
// expires, and signs them out of the web app.
func (s *Store) ResetPassword(ctx context.Context, by, name, hash string, expires time.Duration) error {
	if by == name {
		return ErrOwnAccount
	}
	return s.asAdmin(ctx, by, func(tx pgx.Tx) error {
		if err := changed(tx.Exec(ctx, `UPDATE users SET password_hash = $2, password_expires_at = now() + $3::interval
			WHERE name = $1 AND turned_off_at IS NULL`, name, hash, expires))(ErrNotFound); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM web_sessions WHERE username = $1`, name); err != nil {
			return err
		}
		return record(ctx, tx, by, "password_reset", name)
	})
}

// ChangeOwnPassword replaces the person's password, if the old one is still
// what it was, and signs them out everywhere.
func (s *Store) ChangeOwnPassword(ctx context.Context, name, oldHash, newHash string) error {
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		if err := changed(tx.Exec(ctx, `UPDATE users SET password_hash = $3, password_expires_at = NULL
			WHERE name = $1 AND password_hash = $2 AND turned_off_at IS NULL`, name, oldHash, newHash))(ErrPassword); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM web_sessions WHERE username = $1`, name); err != nil {
			return err
		}
		return record(ctx, tx, name, "password_changed", name)
	})
}

// Proof shows that a request comes from the person and not from someone who found
// their computer unlocked: the hash of the password that they typed again, or
// without a password, the token of a web sign-in that is younger than Within.
type Proof struct {
	PasswordHash string
	Token        string
	Within       time.Duration
}

// ChangeOwnKey replaces the SSH key that the person connects with, or removes it
// if the new one is empty. Lasts is how long web sign-ins last.
func (s *Store) ChangeOwnKey(ctx context.Context, name string, p Proof, key string, lasts time.Duration) error {
	token := sha256.Sum256([]byte(p.Token))
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		if err := lockDirectory(ctx, tx); err != nil {
			return err
		}
		var old, hash string
		var recent bool
		err := tx.QueryRow(ctx, `SELECT authorized_key, password_hash,
			EXISTS (SELECT 1 FROM web_sessions WHERE token_hash = $2 AND username = $1 AND ends_at > now() + $3::interval)
			FROM users WHERE name = $1 AND turned_off_at IS NULL FOR UPDATE`, name, token[:], lasts-p.Within).Scan(&old, &hash, &recent)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			return ErrNotFound
		case err != nil:
			return err
		case hash != p.PasswordHash: // also if there is one and it was not given
			return ErrPassword
		case hash == "" && !recent:
			return ErrSignInAgain
		}
		if _, err := tx.Exec(ctx, `UPDATE users SET authorized_key = $2 WHERE name = $1`, name, key); err != nil {
			return err
		}
		return record(ctx, tx, name, "key_changed", name, Field{"SSH key", fingerprint(old), fingerprint(key)})
	})
}

// TurnOff keeps someone out: it signs them out, removes their access and
// cancels their requests. Their history stays.
func (s *Store) TurnOff(ctx context.Context, by, name string) error {
	if by == name {
		return ErrOwnAccount
	}
	return s.asAdmin(ctx, by, func(tx pgx.Tx) error {
		if err := changed(tx.Exec(ctx, `UPDATE users SET turned_off_at = now() WHERE name = $1 AND turned_off_at IS NULL`, name))(ErrNotFound); err != nil {
			return err
		}
		if err := cleanUp(ctx, tx, by); err != nil {
			return err
		}
		return record(ctx, tx, by, "person_turned_off", name)
	})
}

// cleanUp takes everything from people and devices that are turned off.
func cleanUp(ctx context.Context, tx pgx.Tx, by string) error {
	const off = ` IN (SELECT name FROM users WHERE turned_off_at IS NOT NULL)`
	const offDevice = ` IN (SELECT name FROM devices WHERE turned_off_at IS NOT NULL)`
	if _, err := tx.Exec(ctx, `DELETE FROM web_sessions WHERE username`+off); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE requests SET status = 'cancelled', decided_at = now()
		WHERE status = 'pending' AND (requester`+off+` OR device`+offDevice+`)`); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `UPDATE grants SET removed_at = now(), removed_by = $1
		WHERE removed_at IS NULL AND ends_at > now() AND (username`+off+` OR device`+offDevice+`)`, by)
	return err
}

// TurnOn lets someone back in, with the roles, teams and password they had.
func (s *Store) TurnOn(ctx context.Context, by, name string) error {
	return s.asAdmin(ctx, by, func(tx pgx.Tx) error {
		if err := changed(tx.Exec(ctx, `UPDATE users SET turned_off_at = NULL WHERE name = $1 AND turned_off_at IS NOT NULL`, name))(ErrNotFound); err != nil {
			return err
		}
		return record(ctx, tx, by, "person_turned_on", name)
	})
}

// MakeAdmin gives an existing person the administrator role. It is for the
// first administrator, from the command line.
func (s *Store) MakeAdmin(ctx context.Context, name string) error {
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		if err := lockDirectory(ctx, tx); err != nil {
			return err
		}
		if err := changed(tx.Exec(ctx, `UPDATE users SET roles = CASE WHEN 'admin' = ANY (roles) THEN roles ELSE roles || 'admin'::text END
			WHERE name = $1 AND turned_off_at IS NULL`, name))(ErrNotFound); err != nil {
			return err
		}
		return record(ctx, tx, byCommand, "made_admin", name)
	})
}

// byCommand has spaces, so it is never a person's name.
const byCommand = "the command line"

// TeamInfo is a team as an administrator sees it.
type TeamInfo struct {
	Team
	Devices int `json:"devices"` // how many it owns
}

// Teams returns all teams, with the people in them who are not turned off.
func (s *Store) Teams(ctx context.Context) ([]TeamInfo, error) {
	rows, err := s.db.Query(ctx, `SELECT t.name, `+teamMembers+`, t.all_devices, `+teamAdmins+`,
		(SELECT count(*) FROM devices d WHERE d.owner = t.name AND d.turned_off_at IS NULL) FROM teams t ORDER BY t.name`)
	if err != nil {
		return nil, err
	}
	return collect(rows, func(r pgx.CollectableRow) (t TeamInfo, err error) {
		err = r.Scan(&t.Name, &t.Members, &t.AllDevices, &t.Admins, &t.Devices)
		return t, err
	})
}

const teamMembers = `ARRAY(SELECT m.username FROM team_members m JOIN users u ON u.name = m.username AND u.turned_off_at IS NULL
	WHERE m.team = t.name ORDER BY m.username)`

const teamAdmins = `ARRAY(SELECT m.username FROM team_members m JOIN users u ON u.name = m.username AND u.turned_off_at IS NULL
	WHERE m.team = t.name AND m.admin ORDER BY m.username)`

func allDevices(b bool) string {
	if b {
		return "yes"
	}
	return "no"
}

// AddTeam adds a team without members.
func (s *Store) AddTeam(ctx context.Context, by, name string, all bool) error {
	return s.asAdmin(ctx, by, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO teams (name, all_devices) VALUES ($1, $2)`, name, all); err != nil {
			return err
		}
		return record(ctx, tx, by, "team_added", name, Field{"Covers all devices", "", allDevices(all)})
	})
}

// ChangeTeam renames a team or changes whether it covers all devices. That is
// not possible for one's own team, because it would give oneself more devices.
// Before is whether it covered all devices when the administrator looked.
func (s *Store) ChangeTeam(ctx context.Context, by, name, newName string, before, all bool) error {
	return s.asAdmin(ctx, by, func(tx pgx.Tx) error {
		var was, own bool
		err := tx.QueryRow(ctx, `SELECT all_devices, EXISTS (SELECT 1 FROM team_members WHERE team = $1 AND username = $2) FROM teams WHERE name = $1`, name, by).Scan(&was, &own)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNoTeam
		}
		if err != nil {
			return err
		}
		if was != before {
			return ErrStale
		}
		if own && was != all {
			return ErrOwnAccount
		}
		if _, err := tx.Exec(ctx, `UPDATE teams SET name = $2, all_devices = $3 WHERE name = $1`, name, newName, all); err != nil {
			return err
		}
		return record(ctx, tx, by, "team_changed", name, Field{"Name", name, newName}, Field{"Covers all devices", allDevices(was), allDevices(all)})
	})
}

// RemoveTeam removes a team. Its devices then have no owner.
func (s *Store) RemoveTeam(ctx context.Context, by, name string) error {
	return s.asAdmin(ctx, by, func(tx pgx.Tx) error {
		var members string
		err := tx.QueryRow(ctx, `SELECT array_to_string(`+teamMembers+`, ', ') FROM teams t WHERE t.name = $1`, name).Scan(&members)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNoTeam
		}
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM teams WHERE name = $1`, name); err != nil {
			return err
		}
		return record(ctx, tx, by, "team_removed", name, Field{"Members", members, ""})
	})
}
