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

//go:embed devices.sql
var devicesSchema string

// Problems with changes of devices.
var (
	ErrOwnTeam       = errors.New("another administrator has to give a device to your own team")
	ErrNeedsPassword = errors.New("the device password is needed")
)

// DeviceDetails is what an administrator can see and set about a device, apart
// from its password, which they can only set.
type DeviceDetails struct {
	Vendor   string `json:"vendor"`
	Site     string `json:"site"`
	Owner    string `json:"owner"`
	Address  string `json:"address"`
	Username string `json:"username"`
	HostKey  string `json:"host_key"`
}

// Moved reports whether the gateway would log in somewhere else, or as someone
// else. The password is then needed again: otherwise an administrator could have
// the one that is kept sent to a computer of their own.
func (d DeviceDetails) Moved(old DeviceDetails) bool {
	return d.Address != old.Address || d.Username != old.Username || d.HostKey != old.HostKey
}

func (d DeviceDetails) fields(old DeviceDetails) []Field {
	return []Field{
		{"Vendor", old.Vendor, d.Vendor},
		{"Site", old.Site, d.Site},
		{"Owner", old.Owner, d.Owner},
		{"Address", old.Address, d.Address},
		{"Account", old.Username, d.Username},
		{"Host key", fingerprint(old.HostKey), fingerprint(d.HostKey)},
	}
}

// ManagedDevice is a device as an administrator sees it.
type ManagedDevice struct {
	Name string `json:"name"`
	DeviceDetails
	TurnedOff *time.Time `json:"turned_off"`
}

// DeviceChange adds a device, or changes one.
type DeviceChange struct {
	Name   string
	Before *DeviceDetails // what the administrator saw; nil for a new device
	After  DeviceDetails
	// SealedPassword is encrypted for After. Empty keeps the one there is.
	SealedPassword []byte
}

const selectDevices = `SELECT name, vendor, site, coalesce(owner, ''), address, username, host_key, turned_off_at FROM devices `

// FindDevices searches names, vendors, sites, owners and addresses, and also
// returns how many match. Unless teams is nil, only the devices of those teams
// are found. Devices that are turned off come last.
func (s *Store) FindDevices(ctx context.Context, find string, teams []string, limit int) (found []ManagedDevice, total int, err error) {
	const where = `WHERE strpos(lower(concat_ws(E'\n', name, vendor, site, owner, address)), lower($1)) > 0 AND ($2::text[] IS NULL OR owner = ANY ($2)) `
	if err := s.db.QueryRow(ctx, `SELECT count(*) FROM devices `+where, find, teams).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := s.db.Query(ctx, selectDevices+where+`ORDER BY turned_off_at IS NOT NULL, lower(name) <> lower($1), name LIMIT $3`, find, teams, limit)
	if err != nil {
		return nil, 0, err
	}
	found, err = collect(rows, pgx.RowToStructByPos[ManagedDevice])
	return found, total, err
}

// DevicesNamed returns those of the devices that exist, also if they are turned off.
func (s *Store) DevicesNamed(ctx context.Context, names []string) (map[string]ManagedDevice, error) {
	return devicesNamed(ctx, s.db, names)
}

func devicesNamed(ctx context.Context, q querier, names []string) (map[string]ManagedDevice, error) {
	rows, err := q.Query(ctx, selectDevices+`WHERE name = ANY ($1)`, names)
	if err != nil {
		return nil, err
	}
	found, err := collect(rows, pgx.RowToStructByPos[ManagedDevice])
	out := make(map[string]ManagedDevice, len(found))
	for _, d := range found {
		out[d.Name] = d
	}
	return out, err
}

// SaveDevice adds or changes one device.
func (s *Store) SaveDevice(ctx context.Context, by string, c DeviceChange) error {
	return s.asManager(ctx, by, func(tx pgx.Tx, m manager) error {
		return saveDevices(ctx, tx, by, m, []DeviceChange{c}, nil)
	})
}

// ImportDevices adds and changes many devices, or none of them if there is a
// problem with one. Other devices stay as they are.
func (s *Store) ImportDevices(ctx context.Context, by string, list []DeviceChange) error {
	added := 0
	for _, c := range list {
		if c.Before == nil {
			added++
		}
	}
	return s.asManager(ctx, by, func(tx pgx.Tx, m manager) error {
		counts, err := json.Marshal([]Field{{"Added", "", fmt.Sprint(added)}, {"Changed", "", fmt.Sprint(len(list) - added)}})
		if err != nil {
			return err
		}
		var id int64
		if err := tx.QueryRow(ctx, `INSERT INTO changes (by, action, subject, fields) VALUES ($1, 'devices_imported', 'devices', $2) RETURNING id`,
			by, counts).Scan(&id); err != nil {
			return err
		}
		return saveDevices(ctx, tx, by, m, list, &id)
	})
}

func saveDevices(ctx context.Context, tx pgx.Tx, by string, m manager, list []DeviceChange, partOf *int64) error {
	type row struct {
		Name string `json:"name"`
		DeviceDetails
		SealedPassword []byte `json:"sealed_password"`
	}
	type entry struct {
		Action  string  `json:"action"`
		Subject string  `json:"subject"`
		Fields  []Field `json:"fields"`
	}
	names := make([]string, len(list))
	for i, c := range list {
		names[i] = c.Name
	}
	now, err := devicesNamed(ctx, tx, names)
	if err != nil {
		return err
	}
	var teams []string
	if err := tx.QueryRow(ctx, `SELECT ARRAY(SELECT team FROM team_members WHERE username = $1)`, by).Scan(&teams); err != nil {
		return err
	}
	own := map[string]bool{}
	for _, t := range teams {
		own[t] = true
	}
	rows, entries := make([]row, len(list)), make([]entry, len(list))
	for i, c := range list {
		old, exists := now[c.Name]
		action := "device_changed"
		switch {
		// Not even whether it would have worked, if it is not theirs.
		case !m.manages(c.After.Owner) || c.Before != nil && exists && !m.manages(old.Owner):
			return ErrOtherTeam
		case c.Before == nil && exists:
			return ErrNameTaken
		case c.Before == nil:
			action = "device_added"
		case !exists || old.TurnedOff != nil:
			return ErrNotFound
		case *c.Before != old.DeviceDetails:
			return ErrStale
		// They would then decide who gets access to it.
		case c.After.Owner != old.Owner && own[c.After.Owner]:
			return ErrOwnTeam
		}
		if len(c.SealedPassword) == 0 && (!exists || c.After.Moved(old.DeviceDetails)) {
			return ErrNeedsPassword
		}
		fields := []Field{}
		for _, f := range c.After.fields(old.DeviceDetails) {
			if f.From != f.To {
				fields = append(fields, f)
			}
		}
		if len(c.SealedPassword) > 0 {
			fields = append(fields, Field{"Password", "", "a new one"})
		}
		rows[i] = row{c.Name, c.After, c.SealedPassword}
		entries[i] = entry{action, c.Name, fields}
	}
	devices, err1 := json.Marshal(rows)
	record, err2 := json.Marshal(entries)
	if err := errors.Join(err1, err2); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO devices (name, vendor, site, owner, address, username, host_key, sealed_password)
		SELECT name, vendor, site, nullif(owner, ''), address, username, host_key, decode(coalesce(sealed_password, ''), 'base64')
		FROM json_to_recordset($1) AS d (name text, vendor text, site text, owner text, address text, username text, host_key text, sealed_password text)
		ON CONFLICT (name) DO UPDATE SET vendor = excluded.vendor, site = excluded.site, owner = excluded.owner, address = excluded.address,
		username = excluded.username, host_key = excluded.host_key,
		sealed_password = CASE WHEN excluded.sealed_password = '' THEN devices.sealed_password ELSE excluded.sealed_password END`, devices); err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO changes (by, action, subject, fields, part_of)
		SELECT $1, action, subject, fields, $3 FROM json_to_recordset($2) AS e (action text, subject text, fields jsonb)`, by, record, partOf)
	return err
}

// theirs fails unless the device exists and they manage it.
func theirs(ctx context.Context, tx pgx.Tx, m manager, device string) error {
	found, err := devicesNamed(ctx, tx, []string{device})
	if err != nil {
		return err
	}
	d, exists := found[device]
	if !exists {
		return ErrNotFound
	}
	if !m.manages(d.Owner) {
		return ErrOtherTeam
	}
	return nil
}

// TurnOffDevice keeps everyone off a device: it removes all access to it and
// cancels the requests for it. Its history stays.
func (s *Store) TurnOffDevice(ctx context.Context, by, name string) error {
	return s.asManager(ctx, by, func(tx pgx.Tx, m manager) error {
		if err := theirs(ctx, tx, m, name); err != nil {
			return err
		}
		if err := changed(tx.Exec(ctx, `UPDATE devices SET turned_off_at = now() WHERE name = $1 AND turned_off_at IS NULL`, name))(ErrNotFound); err != nil {
			return err
		}
		if err := cleanUp(ctx, tx, by); err != nil {
			return err
		}
		return record(ctx, tx, by, "device_turned_off", name)
	})
}

// TurnOnDevice lets people ask for the device again.
func (s *Store) TurnOnDevice(ctx context.Context, by, name string) error {
	return s.asManager(ctx, by, func(tx pgx.Tx, m manager) error {
		if err := theirs(ctx, tx, m, name); err != nil {
			return err
		}
		if err := changed(tx.Exec(ctx, `UPDATE devices SET turned_off_at = NULL WHERE name = $1 AND turned_off_at IS NOT NULL`, name))(ErrNotFound); err != nil {
			return err
		}
		return record(ctx, tx, by, "device_turned_on", name)
	})
}
