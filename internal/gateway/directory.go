package gateway

import (
	"bytes"
	"context"
	"crypto/rsa"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/crypto/bcrypt"
	"golang.org/x/crypto/ssh"

	"device-access-manager/internal/store"
)

// The parts of a directory, as in the configuration file and the database.
type (
	Role   = store.Role
	User   = store.User
	Team   = store.Team
	Device = store.Device
)

const (
	RoleEngineer  = store.RoleEngineer
	RoleApprover  = store.RoleApprover
	RoleOperator  = store.RoleOperator
	RoleAdmin     = store.RoleAdmin
	RoleTeamAdmin = store.RoleTeamAdmin
)

// Names become part of recording file names, so they are kept simple.
var validName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

// ValidName reports whether a person or a device can have this name.
func ValidName(name string) bool { return validName.MatchString(name) }

// ValidRole reports whether there is such a role.
func ValidRole(r Role) bool {
	return r == RoleEngineer || r == RoleApprover || r == RoleOperator || r == RoleAdmin
}

// checkDirectory finds mistakes in people, teams and devices. A device may have
// no owner: then only teams with AllDevices can decide on it. Without people and
// teams, owners are not checked, because they are then in the database.
func checkDirectory(d store.Directory) error {
	users, teams, devices, companyIDs := map[string]bool{}, map[string]bool{}, map[string]bool{}, map[string]bool{}
	onlyDevices := len(d.Users) == 0 && len(d.Teams) == 0
	for _, u := range d.Users {
		if !validName.MatchString(u.Name) || users[u.Name] {
			return fmt.Errorf("user name %q is invalid or repeated", u.Name)
		}
		users[u.Name] = true
		if u.CompanyID != "" && companyIDs[u.CompanyID] {
			return fmt.Errorf("user %s: company_id is repeated", u.Name)
		}
		companyIDs[u.CompanyID] = true
		for _, r := range u.Roles {
			if !ValidRole(r) {
				return fmt.Errorf("user %s: unknown role %q", u.Name, r)
			}
		}
		if u.PasswordHash != "" {
			if _, err := bcrypt.Cost([]byte(u.PasswordHash)); err != nil {
				return fmt.Errorf("user %s: password_hash: %w", u.Name, err)
			}
		}
		if u.AuthorizedKey != "" {
			if _, err := parseKey(u.AuthorizedKey); err != nil {
				return fmt.Errorf("user %s: authorized_key: %w", u.Name, err)
			}
		}
	}
	for _, t := range d.Teams {
		if strings.TrimSpace(t.Name) == "" || teams[t.Name] {
			return fmt.Errorf("team name %q is empty or repeated", t.Name)
		}
		teams[t.Name] = true
		for _, m := range t.Members {
			if !users[m] {
				return fmt.Errorf("team %s: there is no user %q", t.Name, m)
			}
		}
		for _, a := range t.Admins {
			if !slices.Contains(t.Members, a) {
				return fmt.Errorf("team %s: the admin %q is not a member", t.Name, a)
			}
		}
	}
	for _, d := range d.Devices {
		if !validName.MatchString(d.Name) || devices[d.Name] {
			return fmt.Errorf("device name %q is invalid or repeated", d.Name)
		}
		devices[d.Name] = true
		if d.Owner != "" && !teams[d.Owner] && !onlyDevices {
			return fmt.Errorf("device %s: there is no team %q", d.Name, d.Owner)
		}
		if _, err := parseKey(d.HostKey); err != nil {
			return fmt.Errorf("device %s: host_key: %w", d.Name, err)
		}
	}
	return nil
}

func parseKey(s string) (ssh.PublicKey, error) {
	k, _, _, _, err := ssh.ParseAuthorizedKey([]byte(s))
	return k, err
}

// CleanKey checks one SSH public key and returns it in its usual form.
func CleanKey(s string) (string, error) {
	k, comment, options, rest, err := ssh.ParseAuthorizedKey([]byte(s))
	if err != nil {
		return "", err
	}
	if len(options) > 0 || len(bytes.TrimSpace(rest)) > 0 {
		return "", errors.New("this is more than one key")
	}
	if weak(k) {
		return "", ErrWeakKey
	}
	return strings.TrimSpace(strings.TrimSpace(string(ssh.MarshalAuthorizedKey(k))) + " " + comment), nil
}

// ErrWeakKey is for keys that could be broken.
var ErrWeakKey = errors.New("this key is too weak")

func weak(k ssh.PublicKey) bool {
	if k.Type() == ssh.InsecureKeyAlgoDSA {
		return true
	}
	c, ok := k.(ssh.CryptoPublicKey)
	if !ok {
		return false
	}
	r, ok := c.CryptoPublicKey().(*rsa.PublicKey)
	return ok && r.N.BitLen() < 2048
}

// KeyOf returns the fingerprint of the person's SSH key, or "" without one.
func (d *Directory) KeyOf(name string) string {
	u := d.user(name)
	if u == nil || u.AuthorizedKey == "" {
		return ""
	}
	k, err := parseKey(u.AuthorizedKey)
	if err != nil {
		return ""
	}
	return ssh.FingerprintSHA256(k)
}

// CleanHostKey checks a device's public key and returns only the key. It also
// takes a line from ssh-keyscan or a known_hosts file.
func CleanHostKey(s string) (string, error) {
	k, _, options, rest, err := ssh.ParseAuthorizedKey([]byte(s))
	if err != nil || len(options) > 0 {
		var marker string
		marker, _, k, _, rest, err = ssh.ParseKnownHosts([]byte(s))
		if err == nil && marker != "" {
			err = errors.New("this is not a plain host key")
		}
	}
	if err != nil {
		return "", err
	}
	if len(bytes.TrimSpace(rest)) > 0 {
		return "", errors.New("this is more than one key")
	}
	return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(k))), nil
}

// Directory answers questions about people, teams and devices. It works on a
// copy of what is in the database, which the gateway renews within about a
// second of a change. If the database does not answer, the last copy stays.
type Directory struct {
	now     atomic.Pointer[snapshot]
	reading sync.Mutex // so that an older copy never replaces a newer one
}

type snapshot struct {
	store.Directory
	version int64
	users   map[string]*User
	devices map[string]*Device
}

// NewDirectory returns a directory with the given contents.
func NewDirectory(d store.Directory) *Directory {
	dir := &Directory{}
	dir.set(d, 0)
	return dir
}

func (d *Directory) set(in store.Directory, version int64) {
	s := &snapshot{in, version, make(map[string]*User, len(in.Users)), make(map[string]*Device, len(in.Devices))}
	for i := range in.Users {
		s.users[in.Users[i].Name] = &in.Users[i]
	}
	for i := range in.Devices {
		s.devices[in.Devices[i].Name] = &in.Devices[i]
	}
	d.now.Store(s)
}

// Refresh reads the directory again if it has changed.
func (d *Directory) Refresh(ctx context.Context, db *store.Store) error {
	d.reading.Lock()
	defer d.reading.Unlock()
	version, err := db.DirectoryVersion(ctx)
	if err != nil || version == d.now.Load().version {
		return err
	}
	in, version, err := db.Directory(ctx)
	if err == nil {
		d.set(in, version)
	}
	return err
}

// Import makes the database match the people, teams and devices in the
// configuration file. Those that are not in the file are turned off, but if the
// file lists no users or no devices at all, they stay as they are.
func Import(ctx context.Context, cfg *Config, db *store.Store, force bool) error {
	if len(cfg.Users) == 0 && len(cfg.Devices) == 0 {
		return errors.New("the configuration file lists no users or devices, so nothing was imported")
	}
	now := NewDirectory(store.Directory{})
	if err := now.Refresh(ctx, db); err != nil {
		return err
	}
	d, err := cfg.directory(now)
	if err != nil {
		return err
	}
	return db.Import(ctx, d, force)
}

// Contents returns everything in the directory. The lists must not be changed
// while others use it.
func (d *Directory) Contents() store.Directory { return d.now.Load().Directory }

func (d *Directory) user(name string) *User { return d.now.Load().users[name] }

// Device returns the named device, or nil.
func (d *Directory) Device(name string) *Device { return d.now.Load().devices[name] }

// Devices returns all devices. The list must not be changed.
func (d *Directory) Devices() []Device { return d.now.Load().Devices }

// HasRole reports whether the named person has the role.
func (d *Directory) HasRole(name string, r Role) bool { return slices.Contains(d.Roles(name), r) }

// Roles returns the named person's roles, also if one comes with a team.
func (d *Directory) Roles(name string) []Role {
	u := d.user(name)
	if u == nil {
		return nil
	}
	if len(d.Manages(name)) > 0 {
		return append(slices.Clone(u.Roles), RoleTeamAdmin)
	}
	return u.Roles
}

// Manages returns the teams that the person is an admin of, never nil.
func (d *Directory) Manages(name string) []string {
	out := []string{}
	for _, t := range d.now.Load().Teams {
		if slices.Contains(t.Admins, name) {
			out = append(out, t.Name)
		}
	}
	return out
}

// hasKey reports whether the SSH key, in its binary form, is the person's.
func (d *Directory) hasKey(name, key string) bool {
	u := d.user(name)
	if u == nil || u.AuthorizedKey == "" {
		return false
	}
	k, err := parseKey(u.AuthorizedKey)
	return err == nil && string(k.Marshal()) == key
}

// passwordCost is the work for each guess: about a quarter of a second.
var passwordCost = 12

// HashPassword prepares a web app password for storing. It fails above 72 bytes.
func HashPassword(password string) (string, error) {
	h, err := bcrypt.GenerateFromPassword([]byte(password), passwordCost)
	return string(h), err
}

// noUserHash is compared when there is no such person, so that the answer takes
// as long as for a wrong password.
var noUserHash = sync.OnceValue(func() []byte {
	h, _ := bcrypt.GenerateFromPassword([]byte("nobody"), passwordCost)
	return h
})

// PasswordHash returns the hash of the person's password, or "".
func (d *Directory) PasswordHash(name string) string {
	if u := d.user(name); u != nil {
		return u.PasswordHash
	}
	return ""
}

// PasswordExpires is set if an administrator gave the person their password.
// They have to replace it before that time.
func (d *Directory) PasswordExpires(name string) *time.Time {
	if u := d.user(name); u != nil {
		return u.PasswordExpires
	}
	return nil
}

// CheckPassword reports whether the password is right for the web app, and
// returns the hash it was compared with. It may still have expired.
func (d *Directory) CheckPassword(name, password string) (hash string, ok bool) {
	u := d.user(name)
	if u == nil || u.PasswordHash == "" {
		bcrypt.CompareHashAndPassword(noUserHash(), []byte(password))
		return "", false
	}
	return u.PasswordHash, bcrypt.CompareHashAndPassword([]byte(u.PasswordHash), []byte(password)) == nil
}

// CompanyUser returns the name of the person with this company account, or "".
func (d *Directory) CompanyUser(id string) string {
	for _, u := range d.now.Load().Users {
		if id != "" && u.CompanyID == id {
			return u.Name
		}
	}
	return ""
}

// Owns reports whether the person is an approver in the team that owns the device.
func (d *Directory) Owns(user, device string) bool {
	dev := d.Device(device)
	return dev != nil && dev.Owner != "" && d.approves(user, func(t Team) bool { return t.Name == dev.Owner })
}

// MayDecide reports whether the person may give or remove access to the device:
// as one of its owners, or through a team for all devices. That somebody cannot
// decide on their own request is checked separately.
func (d *Directory) MayDecide(user, device string) bool {
	return d.Owns(user, device) || d.Device(device) != nil && d.approves(user, func(t Team) bool { return t.AllDevices })
}

// DecidesOn returns the teams through which the person may decide on requests
// for the devices those teams own, or all if they may decide on every device.
func (d *Directory) DecidesOn(user string) (all bool, teams []string) {
	if !d.HasRole(user, RoleApprover) {
		return false, nil
	}
	for _, t := range d.now.Load().Teams {
		if slices.Contains(t.Members, user) {
			all = all || t.AllDevices
			teams = append(teams, t.Name)
		}
	}
	return all, teams
}

func (d *Directory) approves(user string, in func(Team) bool) bool {
	return d.HasRole(user, RoleApprover) && slices.ContainsFunc(d.now.Load().Teams, func(t Team) bool {
		return in(t) && slices.Contains(t.Members, user)
	})
}

// Owners returns the approvers in the team that owns the device.
func (d *Directory) Owners(device string) []string {
	return d.usersWho(func(name string) bool { return d.Owns(name, device) })
}

// CanBeDecided reports whether anybody else may decide on the person's request.
func (d *Directory) CanBeDecided(requester, device string) bool {
	return len(d.usersWho(func(name string) bool { return name != requester && d.MayDecide(name, device) })) > 0
}

func (d *Directory) usersWho(match func(name string) bool) []string {
	out := []string{}
	for _, u := range d.now.Load().Users {
		if match(u.Name) {
			out = append(out, u.Name)
		}
	}
	return out
}
