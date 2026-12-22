package store

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// Role says what a person may do. A person can have several.
type Role string

const (
	// RoleEngineer may connect to devices they have been granted.
	RoleEngineer Role = "engineer"
	// RoleApprover may decide on other people's requests and remove access, for
	// the devices of their teams.
	RoleApprover Role = "approver"
	// RoleOperator may see who is connected now, end sessions and remove access.
	RoleOperator Role = "operator"
	// RoleAdmin may manage people, teams and devices.
	RoleAdmin Role = "admin"
	// RoleTeamAdmin may manage the devices and members of their teams. Nobody is
	// given this role: it comes with being the admin of a team.
	RoleTeamAdmin Role = "team_admin"
)

// User is a person. Engineers sign in to the gateway with an SSH key, and
// everyone to the web app with a password or their company account. Without a
// password hash, only the company account works.
type User struct {
	Name          string `json:"name"`
	Roles         []Role `json:"roles"`
	AuthorizedKey string `json:"authorized_key,omitempty"`
	PasswordHash  string `json:"password_hash,omitempty"`
	CompanyID     string `json:"company_id,omitempty"` // who they are to company sign-in
	// PasswordExpires is set until they replace the password they were given.
	PasswordExpires *time.Time `json:"-"`
}

// Team is a group of people. A team owns the devices that name it as their
// owner, and its approvers decide who gets access to them.
type Team struct {
	Name    string   `json:"name"`
	Members []string `json:"members"`
	// AllDevices lets the team's approvers decide on every device, for when the
	// owners are away. Give it to few people.
	AllDevices bool `json:"all_devices,omitempty"`
	// Admins are the members who manage the team: its devices and who is in it.
	Admins []string `json:"admins,omitempty"`
}

// Device is a network device and the account the gateway uses on it.
type Device struct {
	Name     string `json:"name"`
	Vendor   string `json:"vendor,omitempty"`
	Site     string `json:"site,omitempty"`
	Owner    string `json:"owner,omitempty"` // the team that decides who gets access
	Address  string `json:"address"`
	Username string `json:"username"`
	HostKey  string `json:"host_key"`
	// SealedPassword is encrypted. The store cannot read it.
	SealedPassword []byte `json:"sealed_password,omitempty"`
}

// Directory is everyone who may use the system, their teams, and the devices.
type Directory struct {
	Users   []User
	Teams   []Team
	Devices []Device
}

//go:embed directory.sql
var directorySchema string

const selectVersion = `SELECT version FROM directory_version`

// DirectoryVersion returns a number that changes with every change to the directory.
func (s *Store) DirectoryVersion(ctx context.Context) (v int64, err error) {
	err = s.db.QueryRow(ctx, selectVersion).Scan(&v)
	return v, err
}

// Directory returns everyone and everything that is not turned off, and the version.
func (s *Store) Directory(ctx context.Context) (d Directory, version int64, err error) {
	// All parts must be from the same moment.
	err = pgx.BeginTxFunc(ctx, s.db, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, selectVersion).Scan(&version); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `SELECT name, roles, authorized_key, password_hash, company_id, password_expires_at
			FROM users WHERE turned_off_at IS NULL ORDER BY name`)
		if err != nil {
			return err
		}
		if d.Users, err = collect(rows, pgx.RowToStructByPos[User]); err != nil {
			return err
		}
		rows, err = tx.Query(ctx, `SELECT t.name, `+teamMembers+`, t.all_devices, `+teamAdmins+` FROM teams t ORDER BY t.name`)
		if err != nil {
			return err
		}
		if d.Teams, err = collect(rows, pgx.RowToStructByPos[Team]); err != nil {
			return err
		}
		rows, err = tx.Query(ctx, `SELECT name, vendor, site, coalesce(owner, ''), address, username, host_key, sealed_password
			FROM devices WHERE turned_off_at IS NULL ORDER BY name`)
		if err != nil {
			return err
		}
		d.Devices, err = collect(rows, pgx.RowToStructByPos[Device])
		return err
	})
	return d, version, err
}

// ErrChangedOnPage protects what was changed in the web app from an import.
var ErrChangedOnPage = errors.New("people, teams or devices were changed in the web app since the last import, and this import would undo that")

// Import makes the database match d. It adds and updates people and devices,
// turns off those that are not in d, and replaces the teams. If d has no
// people, then people and teams stay as they are, and if it has no devices,
// then those do. Changes made in the web app are only undone with force.
func (s *Store) Import(ctx context.Context, d Directory, force bool) error {
	_, err := s.saveDirectory(ctx, d, force, false)
	return err
}

// FirstDirectory saves d if there were never any people or devices, and
// reports whether it did.
func (s *Store) FirstDirectory(ctx context.Context, d Directory) (bool, error) {
	return s.saveDirectory(ctx, d, true, true)
}

const byImport = "an import" // never a person's name, because of the space

func (s *Store) saveDirectory(ctx context.Context, d Directory, force, onlyFirst bool) (saved bool, err error) {
	users, err1 := json.Marshal(d.Users)
	teams, err2 := json.Marshal(append([]Team{}, d.Teams...))
	devices, err3 := json.Marshal(d.Devices)
	if err := errors.Join(err1, err2, err3); err != nil {
		return false, err
	}
	type query struct {
		sql  string
		args []any
	}
	queries := []query{}
	if len(d.Users) > 0 {
		queries = append(queries,
			// Whoever signed in with a password or company account that is replaced is signed out.
			query{`DELETE FROM web_sessions s USING users u
				LEFT JOIN json_to_recordset($1) AS n (name text, password_hash text, company_id text) ON n.name = u.name
				WHERE s.username = u.name AND (u.password_hash <> coalesce(n.password_hash, '') OR u.company_id <> coalesce(n.company_id, ''))`, []any{users}},
			// Everyone is turned off first, and those in d back on. Company
			// accounts are cleared because one may move to another person.
			query{`UPDATE users SET company_id = '', turned_off_at = coalesce(turned_off_at, now())`, nil},
			query{`INSERT INTO users (name, roles, authorized_key, password_hash, company_id)
				SELECT name, coalesce(roles, '{}'), coalesce(authorized_key, ''), coalesce(password_hash, ''), coalesce(company_id, '')
				FROM json_to_recordset($1) AS u (name text, roles text[], authorized_key text, password_hash text, company_id text)
				ON CONFLICT (name) DO UPDATE SET roles = excluded.roles, authorized_key = excluded.authorized_key,
				password_hash = excluded.password_hash, password_expires_at = NULL, company_id = excluded.company_id, turned_off_at = NULL`, []any{users}},
			query{`DELETE FROM team_members`, nil},
			// Teams that stay are not removed, because their devices would lose their owner.
			query{`DELETE FROM teams WHERE name NOT IN (SELECT name FROM json_to_recordset($1) AS t (name text))`, []any{teams}},
			query{`INSERT INTO teams (name, all_devices) SELECT name, coalesce(all_devices, false)
				FROM json_to_recordset($1) AS t (name text, all_devices boolean)
				ON CONFLICT (name) DO UPDATE SET all_devices = excluded.all_devices`, []any{teams}},
			query{`INSERT INTO team_members (team, username) SELECT DISTINCT name, unnest(members)
				FROM json_to_recordset($1) AS t (name text, members text[])`, []any{teams}},
			query{`UPDATE team_members m SET admin = true FROM json_to_recordset($1) AS t (name text, admins text[])
				WHERE m.team = t.name AND m.username = ANY (t.admins)`, []any{teams}})
	}
	if len(d.Devices) > 0 {
		queries = append(queries,
			query{`UPDATE devices SET turned_off_at = coalesce(turned_off_at, now())`, nil},
			query{`INSERT INTO devices (name, vendor, site, owner, address, username, host_key, sealed_password)
				SELECT name, coalesce(vendor, ''), coalesce(site, ''), owner, address, username, host_key, decode(sealed_password, 'base64')
				FROM json_to_recordset($1) AS d (name text, vendor text, site text, owner text, address text, username text, host_key text, sealed_password text)
				ON CONFLICT (name) DO UPDATE SET vendor = excluded.vendor, site = excluded.site, owner = excluded.owner, address = excluded.address,
				username = excluded.username, host_key = excluded.host_key, sealed_password = excluded.sealed_password, turned_off_at = NULL`, []any{devices}})
	}
	err = pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		if err := lockDirectory(ctx, tx); err != nil {
			return err
		}
		if onlyFirst {
			var used bool
			err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM users) OR EXISTS (SELECT 1 FROM devices)`).Scan(&used)
			if err != nil || used {
				return err
			}
		}
		if !force {
			var changed bool
			err := tx.QueryRow(ctx, `SELECT $1 AND EXISTS (SELECT 1 FROM changes WHERE action <> 'imported' AND action NOT LIKE 'device%'
					AND id > coalesce((SELECT max(id) FROM changes WHERE action = 'imported' AND subject LIKE 'people%'), 0))
				OR $2 AND EXISTS (SELECT 1 FROM changes WHERE action LIKE 'device%'
					AND id > coalesce((SELECT max(id) FROM changes WHERE action = 'imported' AND subject LIKE '%devices'), 0))`,
				len(d.Users) > 0, len(d.Devices) > 0).Scan(&changed)
			if err != nil {
				return err
			}
			if changed {
				return ErrChangedOnPage
			}
		}
		for _, q := range queries {
			if _, err := tx.Exec(ctx, q.sql, q.args...); err != nil {
				return err
			}
		}
		if err := cleanUp(ctx, tx, byImport); err != nil {
			return err
		}
		subject, counts := "devices", []Field{}
		if len(d.Users) > 0 {
			subject = "people and teams"
			counts = append(counts, Field{"People", "", fmt.Sprint(len(d.Users))}, Field{"Teams", "", fmt.Sprint(len(d.Teams))})
			if len(d.Devices) > 0 {
				subject = "people, teams and devices"
			}
		}
		if len(d.Devices) > 0 {
			counts = append(counts, Field{"Devices", "", fmt.Sprint(len(d.Devices))})
		}
		saved = true
		return record(ctx, tx, byImport, "imported", subject, counts...)
	})
	return saved && err == nil, err
}
