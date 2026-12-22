package gateway

import (
	"bytes"
	"context"
	"crypto/cipher"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"golang.org/x/crypto/ssh"

	"device-access-manager/internal/store"
)

// Config is the gateway's JSON configuration. Relative paths are resolved
// from the folder holding the file.
type Config struct {
	Listen        string `json:"listen"`
	Dashboard     string `json:"dashboard_listen,omitempty"` // empty turns the dashboard off
	HostKeyFile   string `json:"host_key_file"`
	RecordingsDir string `json:"recordings_dir"`
	// EncryptionKey is the key for the device passwords in the database.
	EncryptionKey KeySource `json:"encryption_key"`
	// DatabaseURL is the PostgreSQL to use, unless DATABASE_URL is set in the
	// environment or in .env. An address with a password belongs there.
	DatabaseURL string `json:"database_url,omitempty"`

	// People, teams and devices are kept in the database. These are copied into
	// it when it has none yet, or when asked with Import, and can then be left
	// out. Teams belong together with users.
	Users   []User        `json:"users,omitempty"`
	Teams   []Team        `json:"teams,omitempty"`
	Devices []DeviceEntry `json:"devices,omitempty"`

	// Company turns on sign-in with company accounts.
	Company *CompanySignIn `json:"company_sign_in,omitempty"`

	dir     string // of the file
	hostKey ssh.Signer
	key     cipher.AEAD
}

// DeviceEntry is a device in the configuration file. The password file is only
// read to copy the password into the database, and can then be deleted. Leave it
// out to keep the password that the database has.
type DeviceEntry struct {
	Device
	PasswordFile string `json:"password_file,omitempty"`
}

// LoadConfig reads and checks a configuration file and the secrets it names.
func LoadConfig(path string) (*Config, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var c Config
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&c); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}

	// This early version is not ready to be reachable from a network.
	if err := checkLoopback(c.Listen); err != nil {
		return nil, fmt.Errorf("listen: %w", err)
	}
	if c.Dashboard != "" {
		if err := checkLoopback(c.Dashboard); err != nil {
			return nil, fmt.Errorf("dashboard_listen: %w", err)
		}
	}

	c.dir = filepath.Dir(path)
	if c.RecordingsDir == "" {
		return nil, fmt.Errorf("recordings_dir is missing")
	}
	c.RecordingsDir = c.resolve(c.RecordingsDir)

	pem, err := readSecret(c.resolve(c.HostKeyFile))
	if err != nil {
		return nil, fmt.Errorf("host_key_file: %w", err)
	}
	if c.hostKey, err = ssh.ParsePrivateKey(pem); err != nil {
		return nil, fmt.Errorf("host_key_file: %w", err)
	}

	if c.Company != nil {
		if c.Dashboard == "" {
			return nil, fmt.Errorf("company_sign_in needs dashboard_listen")
		}
		if err := c.Company.Load(c.resolve); err != nil {
			return nil, fmt.Errorf("company_sign_in: %w", err)
		}
	}

	if err := c.LoadKey(); err != nil {
		return nil, err
	}
	if len(c.Users) == 0 && len(c.Teams) > 0 {
		return nil, fmt.Errorf("teams can only be listed together with users")
	}
	devices := make([]Device, len(c.Devices))
	for i, d := range c.Devices {
		devices[i] = d.Device
	}
	if err := checkDirectory(store.Directory{Users: c.Users, Teams: c.Teams, Devices: devices}); err != nil {
		return nil, err
	}
	return &c, nil
}

// LoadKey reads the key for the device passwords.
func (c *Config) LoadKey() error {
	text, err := c.EncryptionKey.read(context.Background(), c.resolve)
	if err == nil {
		c.key, err = parseEncryptionKey(text)
	}
	if err != nil {
		return fmt.Errorf("encryption_key: %w", err)
	}
	return nil
}

func checkLoopback(addr string) error {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return err
	}
	if ip := net.ParseIP(host); ip == nil || !ip.IsLoopback() {
		return fmt.Errorf("%q must be a loopback address such as 127.0.0.1", host)
	}
	return nil
}

// readSecret refuses files that other accounts on the computer can read.
func readSecret(path string) ([]byte, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if info.Mode().Perm()&0o077 != 0 {
		return nil, fmt.Errorf("%s can be read by other accounts; run chmod 600 on it", path)
	}
	return os.ReadFile(path)
}

// readSecretText is readSecret without the line break that editors add.
func readSecretText(path string) (string, error) {
	b, err := readSecret(path)
	if err != nil {
		return "", err
	}
	s := strings.TrimSpace(string(b))
	if s == "" {
		return "", fmt.Errorf("%s is empty", path)
	}
	return s, nil
}

// directory returns the people, teams and devices in the file, with the device
// passwords sealed. Passwords that are not in the file come from now, what the
// database has.
func (c *Config) directory(now *Directory) (store.Directory, error) {
	out := store.Directory{Users: c.Users, Teams: c.Teams, Devices: make([]Device, len(c.Devices))}
	for i, d := range c.Devices {
		if len(c.Users) == 0 && d.Owner != "" && !slices.ContainsFunc(now.Contents().Teams, func(t Team) bool { return t.Name == d.Owner }) {
			return out, fmt.Errorf("device %s: there is no team %q", d.Name, d.Owner)
		}
		if d.PasswordFile == "" {
			old := now.Device(d.Name)
			if old == nil {
				return out, fmt.Errorf("device %s: password_file is needed, because the database has no password for it", d.Name)
			}
			pw, err := unseal(c.key, old)
			if err != nil {
				return out, fmt.Errorf("device %s: %w", d.Name, err)
			}
			d.SealedPassword = seal(c.key, &d.Device, pw)
			out.Devices[i] = d.Device
			continue
		}
		b, err := readSecret(c.resolve(d.PasswordFile))
		if err != nil {
			return out, fmt.Errorf("device %s: password_file: %w", d.Name, err)
		}
		pw := strings.TrimRight(string(b), "\r\n")
		if pw == "" {
			return out, fmt.Errorf("device %s: password_file is empty", d.Name)
		}
		d.SealedPassword = seal(c.key, &d.Device, pw)
		out.Devices[i] = d.Device
	}
	return out, nil
}

func (c *Config) resolve(path string) string {
	if filepath.IsAbs(path) {
		return path
	}
	return filepath.Join(c.dir, path)
}
