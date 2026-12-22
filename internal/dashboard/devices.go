package dashboard

import (
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"device-access-manager/internal/gateway"
	"device-access-manager/internal/store"
)

const (
	importPath    = "/api/admin/import-devices"
	maxImport     = 10 << 20 // bytes
	maxImportRows = 20_000
	maxProblems   = 50 // shown at once
)

const needsPassword = "Enter the device password again, because the address, account or host key is different."

var hostName = regexp.MustCompile(`^[A-Za-z0-9_]([A-Za-z0-9_.-]{0,251}[A-Za-z0-9_])?$`)

// cleanAddress returns the address with its port, which is 22 if it is left out.
func cleanAddress(s string) (string, bool) {
	s = strings.TrimSpace(s)
	host, port, err := net.SplitHostPort(s)
	if err != nil {
		host, port = strings.TrimSuffix(strings.TrimPrefix(s, "["), "]"), "22"
	}
	n, err := strconv.ParseUint(port, 10, 16)
	if err != nil || n == 0 {
		return "", false
	}
	if _, err := netip.ParseAddr(host); err != nil && !hostName.MatchString(host) {
		return "", false
	}
	return net.JoinHostPort(host, strconv.FormatUint(n, 10)), true
}

// tidyDevice checks what an administrator entered about a device. What means the
// same as before stays exactly as it was, because the password is tied to it.
func tidyDevice(d *store.DeviceDetails, before *store.DeviceDetails) error {
	for _, f := range []struct {
		value *string
		what  string
	}{{&d.Vendor, "vendor"}, {&d.Site, "site"}, {&d.Username, "account"}} {
		*f.value = strings.TrimSpace(*f.value)
		if utf8.RuneCountInString(*f.value) > 100 || strings.ContainsFunc(*f.value, unicode.IsControl) {
			return bad("Use up to 100 characters for the " + f.what + ".")
		}
	}
	if d.Username == "" {
		return bad("Enter the account that the gateway uses on the device.")
	}
	d.Owner = strings.TrimSpace(d.Owner)
	address, ok := cleanAddress(d.Address)
	if !ok {
		return bad("The address is not valid. Write it like 192.0.2.1, or 192.0.2.1:22 with a port.")
	}
	key, err := gateway.CleanHostKey(d.HostKey)
	if err != nil {
		return bad("This is not an SSH host key. It is one line, for example ssh-ed25519 AAAA…")
	}
	d.Address, d.HostKey = address, key
	if before != nil {
		if a, ok := cleanAddress(before.Address); ok && a == address {
			d.Address = before.Address
		}
		if k, err := gateway.CleanHostKey(before.HostKey); err == nil && k == key {
			d.HostKey = before.HostKey
		}
	}
	return nil
}

// deviceChange checks a new or changed device and encrypts its password. An
// empty password keeps the one there is.
func (s *Server) deviceChange(name string, before *store.DeviceDetails, after store.DeviceDetails, password string) (store.DeviceChange, error) {
	out := store.DeviceChange{Name: name, Before: before}
	if err := tidyDevice(&after, before); err != nil {
		return out, err
	}
	out.After = after
	switch {
	case password == "" && before == nil:
		return out, bad("Enter the password of the account on the device.")
	case password == "" && after.Moved(*before):
		return out, bad(needsPassword)
	case password == "":
		return out, nil
	case len(password) > 1024 || !utf8.ValidString(password) || strings.ContainsFunc(password, unicode.IsControl):
		return out, bad("This device password is not valid.")
	}
	out.SealedPassword = s.cfg.SealPassword(name, after, password)
	return out, nil
}

func (s *Server) manageDevices(r *http.Request, user string) (any, error) {
	found, total, err := s.db.FindDevices(r.Context(), searchText(r), s.managedTeams(user), maxDevices)
	return map[string]any{"total": total, "items": found}, err
}

func searchText(r *http.Request) string {
	return strings.TrimSpace(strings.ReplaceAll(r.URL.Query().Get("find"), "\x00", ""))
}

type deviceForm struct {
	store.DeviceDetails
	Name     string
	Password string
	Before   *store.DeviceDetails // what the form showed at first
}

func (s *Server) addDevice(r *http.Request, user string) (any, error) {
	var in deviceForm
	if err := read(r, &in); err != nil {
		return nil, err
	}
	name := strings.TrimSpace(in.Name)
	if !gateway.ValidName(name) {
		return nil, bad(badDeviceName)
	}
	c, err := s.deviceChange(name, nil, in.DeviceDetails, in.Password)
	if err != nil {
		return nil, err
	}
	return nil, s.managed(r.Context(), user, "device added", name, s.db.SaveDevice(r.Context(), user, c))
}

const badDeviceName = "Use up to 64 letters, digits, dots, dashes and underscores for the name, without spaces."

func (s *Server) changeDevice(r *http.Request, user string) (any, error) {
	var in deviceForm
	if err := read(r, &in); err != nil {
		return nil, err
	}
	if in.Before == nil {
		return nil, bad("The request does not say what was there before.")
	}
	name := r.PathValue("name")
	c, err := s.deviceChange(name, in.Before, in.DeviceDetails, in.Password)
	if err != nil {
		return nil, err
	}
	return nil, s.managed(r.Context(), user, "device changed", name, s.db.SaveDevice(r.Context(), user, c))
}

func (s *Server) turnOffDevice(r *http.Request, user string) (any, error) {
	name := r.PathValue("name")
	return nil, s.managed(r.Context(), user, "device turned off", name, s.db.TurnOffDevice(r.Context(), user, name))
}

func (s *Server) turnOnDevice(r *http.Request, user string) (any, error) {
	name := r.PathValue("name")
	return nil, s.managed(r.Context(), user, "device turned on", name, s.db.TurnOnDevice(r.Context(), user, name))
}

// lineProblem is a mistake in one line of an imported file.
type lineProblem struct {
	Line int    `json:"line"`
	Text string `json:"text"`
}

// importResult is what an import would do, or why it cannot be done.
type importResult struct {
	Added     int           `json:"added"`
	Changed   int           `json:"changed"`
	Unchanged int           `json:"unchanged"`
	Wrong     int           `json:"wrong"` // how many problems there are
	Problems  []lineProblem `json:"problems"`
}

// importDevices adds and changes the devices in a CSV file. With check, it only
// says what would happen. To do it, the request repeats those numbers, so that
// nothing else happens than what the administrator agreed to.
func (s *Server) importDevices(r *http.Request, user string) (any, error) {
	var in struct {
		CSV            string
		Check          bool
		Added, Changed int
	}
	if err := read(r, &in); err != nil {
		return nil, err
	}
	rows, problems, err := parseDevices(in.CSV)
	if err != nil {
		return nil, err
	}
	list, out, err := s.importChanges(r.Context(), user, rows, problems)
	if err != nil || in.Check {
		return out, err
	}
	switch {
	case out.Wrong > 0 || out.Added != in.Added || out.Changed != in.Changed:
		return nil, failure{http.StatusConflict, "The devices were changed in the meantime. Choose the file again."}
	case len(list) == 0:
		return nil, bad("Nothing in this file is new.")
	}
	return nil, s.managed(r.Context(), user, "devices imported", strconv.Itoa(len(list)), s.db.ImportDevices(r.Context(), user, list))
}

func (s *Server) importChanges(ctx context.Context, user string, rows []deviceRow, problems []lineProblem) ([]store.DeviceChange, importResult, error) {
	out := importResult{}
	names := make([]string, len(rows))
	for i, row := range rows {
		names[i] = row.values["name"]
	}
	now, err := s.db.DevicesNamed(ctx, names)
	if err != nil {
		return nil, out, err
	}
	teams := map[string]bool{"": false} // and whether the administrator is in it
	for _, t := range s.dir.Contents().Teams {
		teams[t.Name] = slices.Contains(t.Members, user)
	}
	mine := s.managedTeams(user)
	list, lines := []store.DeviceChange{}, map[string]int{}
	for _, row := range rows {
		c, err := s.rowChange(row, now, teams, mine, lines)
		if err != nil {
			problems = append(problems, lineProblem{row.line, err.Error()})
			continue
		}
		switch {
		case c.Before == nil:
			out.Added++
		case c.After == *c.Before && c.SealedPassword == nil:
			out.Unchanged++
			continue
		default:
			out.Changed++
		}
		list = append(list, c)
	}
	slices.SortStableFunc(problems, func(a, b lineProblem) int { return a.Line - b.Line })
	out.Wrong, out.Problems = len(problems), append([]lineProblem{}, problems[:min(len(problems), maxProblems)]...)
	return list, out, nil
}

// rowChange turns a line of the file into a change. A column that the file does
// not have leaves devices as they are. Unless mine is nil, the devices must
// belong to one of those teams.
func (s *Server) rowChange(row deviceRow, now map[string]store.ManagedDevice, teams map[string]bool, mine []string, lines map[string]int) (store.DeviceChange, error) {
	name := row.values["name"]
	if !gateway.ValidName(name) {
		return store.DeviceChange{}, bad(badDeviceName)
	}
	if first := lines[name]; first != 0 {
		return store.DeviceChange{}, bad(fmt.Sprintf("%s is already in line %d.", name, first))
	}
	lines[name] = row.line
	var before *store.DeviceDetails
	var after store.DeviceDetails
	if old, exists := now[name]; exists {
		if mine != nil && !slices.Contains(mine, old.Owner) {
			return store.DeviceChange{}, bad(name + " belongs to another team.")
		}
		if old.TurnedOff != nil {
			return store.DeviceChange{}, bad(name + " is turned off. Turn it on first.")
		}
		before, after = &old.DeviceDetails, old.DeviceDetails
	}
	for column, into := range map[string]*string{
		"vendor": &after.Vendor, "site": &after.Site, "owner": &after.Owner,
		"address": &after.Address, "username": &after.Username, "host_key": &after.HostKey,
	} {
		if v, ok := row.values[column]; ok {
			*into = v
		}
	}
	if len(mine) == 1 && before == nil && after.Owner == "" {
		after.Owner = mine[0]
	}
	if mine != nil && !slices.Contains(mine, after.Owner) {
		return store.DeviceChange{}, bad("The owner has to be your own team.")
	}
	c, err := s.deviceChange(name, before, after, row.values["password"])
	if err != nil {
		return c, err
	}
	own, exists := teams[c.After.Owner]
	if !exists {
		return c, bad("There is no team " + strconv.Quote(c.After.Owner) + ".")
	}
	if own && before != nil && before.Owner != c.After.Owner {
		return c, adminProblems[store.ErrOwnTeam]
	}
	return c, nil
}

// deviceRow is a line of a CSV file, with the values by column.
type deviceRow struct {
	line   int
	values map[string]string
}

var deviceColumns = []string{"name", "address", "username", "password", "host_key", "vendor", "site", "owner"}

// parseDevices reads a CSV file whose first line names the columns, in any
// order. Problems never repeat what is in the file, because of the passwords.
func parseDevices(text string) (rows []deviceRow, problems []lineProblem, err error) {
	text = strings.TrimPrefix(text, "\ufeff") // Excel writes this at the start
	if strings.Contains(text, "\x00") {
		return nil, nil, bad("This is not a CSV file.")
	}
	in := csv.NewReader(strings.NewReader(text))
	// Excel uses semicolons where the comma is for decimals.
	if first, _, _ := strings.Cut(text, "\n"); strings.Contains(first, ";") && !strings.Contains(first, ",") {
		in.Comma = ';'
	}
	header, err := in.Read()
	if err != nil {
		return nil, nil, bad("The file is empty, or its first line cannot be read.")
	}
	for i, h := range header {
		header[i] = strings.ReplaceAll(strings.ToLower(strings.TrimSpace(h)), " ", "_")
		if !slices.Contains(deviceColumns, header[i]) || slices.Contains(header[:i], header[i]) {
			return nil, nil, bad(fmt.Sprintf("Column %d is unknown or repeated. The first line must name the columns: %s.", i+1, strings.Join(deviceColumns, ", ")))
		}
	}
	if !slices.Contains(header, "name") {
		return nil, nil, bad("The file has no column called name.")
	}
	for {
		record, err := in.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if errors.Is(err, csv.ErrFieldCount) {
			line, _ := in.FieldPos(0)
			problems = append(problems, lineProblem{line, fmt.Sprintf("This line has %d values, but there are %d columns.", len(record), len(header))})
			continue
		}
		if parse := (*csv.ParseError)(nil); errors.As(err, &parse) {
			problems = append(problems, lineProblem{parse.StartLine, "The quotation marks are not right, so the file cannot be read from here on. Inside a value, write them twice."})
			break
		}
		if err != nil {
			return nil, nil, err
		}
		if !slices.ContainsFunc(record, func(v string) bool { return strings.TrimSpace(v) != "" }) {
			continue // spreadsheets often leave such lines at the end
		}
		if len(rows) == maxImportRows {
			return nil, nil, bad(fmt.Sprintf("Import at most %d devices at once. Split the file.", maxImportRows))
		}
		line, _ := in.FieldPos(0)
		row := deviceRow{line, make(map[string]string, len(header))}
		for i, v := range record {
			if header[i] != "password" { // spaces may belong to a password
				v = strings.TrimSpace(v)
			}
			row.values[header[i]] = v
		}
		rows = append(rows, row)
	}
	if len(rows) == 0 && len(problems) == 0 {
		return nil, nil, bad("The file has no devices.")
	}
	return rows, problems, nil
}
