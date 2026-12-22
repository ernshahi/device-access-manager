// Package settings reads settings that differ between installations, and
// secrets such as the address of the database. They come from the environment
// or from a file called .env, which stays out of Git.
package settings

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"regexp"
	"strings"
)

// The settings there are. List new ones in .env.example too.
const (
	// DatabaseURL is the PostgreSQL that the gateway uses.
	DatabaseURL = "DATABASE_URL"
	// DemoDatabaseURL is the one for the demo. It has its own name, so that the
	// demo never puts its imitation devices into a real installation.
	DemoDatabaseURL = "DEMO_DATABASE_URL"
)

// Settings are the values from a file. Those in the environment go first.
type Settings map[string]string

// Get returns the value of a setting, or "" if there is none.
func (s Settings) Get(name string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return s[name]
}

var line = regexp.MustCompile(`^(?:export\s+)?([A-Za-z_][A-Za-z0-9_]*)\s*=\s*(.*)$`)

// Load reads a file with lines like NAME=value. The value can be in quotation
// marks, and lines that start with # are comments. A file that does not exist
// has no settings. Problems never repeat what is in the file.
func Load(path string) (Settings, error) {
	info, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return Settings{}, nil
	}
	if err != nil {
		return nil, err
	}
	if info.Mode().Perm()&0o077 != 0 {
		return nil, fmt.Errorf("%s can be read by other accounts; run chmod 600 on it", path)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	out := Settings{}
	for i, l := range strings.Split(strings.TrimPrefix(string(b), "\ufeff"), "\n") {
		l = strings.TrimSpace(l)
		if l == "" || l[0] == '#' {
			continue
		}
		m := line.FindStringSubmatch(l)
		if m == nil {
			return nil, fmt.Errorf("%s: line %d is not like NAME=value", path, i+1)
		}
		name, value := m[1], m[2]
		if _, twice := out[name]; twice {
			return nil, fmt.Errorf("%s: line %d sets %s again", path, i+1, name)
		}
		if value != "" && (value[0] == '"' || value[0] == '\'') {
			if len(value) < 2 || value[len(value)-1] != value[0] {
				return nil, fmt.Errorf("%s: line %d has no closing quotation mark", path, i+1)
			}
			value = value[1 : len(value)-1]
		}
		out[name] = value
	}
	return out, nil
}
