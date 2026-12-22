package dashboard

import (
	"context"
	"fmt"
	"maps"
	"net/http"
	"strings"
	"testing"

	"device-access-manager/internal/store"
	"device-access-manager/internal/storetest"
)

const (
	hostKey      = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOMqqnkVzrm0SdG6UOoqKLsabgH5C9okWi0dh2l9GKJl"
	deviceSecret = "a device secret"
)

func managed(t *testing.T, s *Server, name string) store.ManagedDevice {
	t.Helper()
	found, err := s.db.DevicesNamed(context.Background(), []string{name})
	if err != nil || len(found) != 1 {
		t.Fatalf("%s: %d found, %v", name, len(found), err)
	}
	return found[name]
}

func TestAddAndChangeADevice(t *testing.T) {
	t.Parallel()
	s := newServer(t)
	ada := as(s, "ada")
	form := map[string]any{"name": "r9", "address": "192.0.2.9", "username": "gw", "host_key": "192.0.2.9 " + hostKey + "\n", "owner": "South", "site": "west", "password": deviceSecret}
	but := func(more map[string]any) map[string]any {
		out := maps.Clone(form)
		maps.Copy(out, more)
		return out
	}
	for name, more := range map[string]map[string]any{
		"name with a space": {"name": "r 9"}, "no address": {"address": ""}, "bad port": {"address": "192.0.2.9:99999"},
		"address with a path": {"address": "a/b"}, "no account": {"username": " "}, "not a key": {"host_key": "hello"},
		"revoked key": {"host_key": "@revoked * " + hostKey}, "no password": {"password": ""}, "password with a line break": {"password": "a\nb"},
	} {
		expect(t, name, do(s, "POST", "/api/admin/devices", but(more), ada), http.StatusBadRequest)
	}
	expect(t, "unknown team", do(s, "POST", "/api/admin/devices", but(map[string]any{"owner": "typo"}), ada), http.StatusConflict)
	expect(t, "add", do(s, "POST", "/api/admin/devices", form, ada), http.StatusNoContent)
	expect(t, "add again", do(s, "POST", "/api/admin/devices", form, ada), http.StatusConflict)
	before := managed(t, s, "r9").DeviceDetails
	if before.Address != "192.0.2.9:22" || before.HostKey != hostKey || s.dir.Device("r9") == nil {
		t.Errorf("got %+v", before)
	}

	change := func(edit func(d *store.DeviceDetails), password string) int {
		after := before
		edit(&after)
		body := map[string]any{"vendor": after.Vendor, "site": after.Site, "owner": after.Owner, "address": after.Address,
			"username": after.Username, "host_key": after.HostKey, "password": password, "before": before}
		return do(s, "POST", "/api/admin/devices/r9", body, ada).Code
	}
	sealed := string(s.dir.Device("r9").SealedPassword)
	// The kept password must not be sent anywhere else.
	for name, edit := range map[string]func(*store.DeviceDetails){
		"address":  func(d *store.DeviceDetails) { d.Address = "198.51.100.1" },
		"account":  func(d *store.DeviceDetails) { d.Username = "root" },
		"host key": func(d *store.DeviceDetails) { d.HostKey = strings.Replace(hostKey, "GKJl", "GKJk", 1) },
	} {
		if c := change(edit, ""); c != http.StatusBadRequest {
			t.Errorf("another %s without the password: %d", name, c)
		}
	}
	if c := change(func(d *store.DeviceDetails) { d.Site, d.Address = "east", "192.0.2.9" }, ""); c != http.StatusNoContent {
		t.Errorf("another site: %d", c)
	}
	if d := s.dir.Device("r9"); d.Site != "east" || string(d.SealedPassword) != sealed {
		t.Errorf("got %+v", d)
	}
	if c := change(func(d *store.DeviceDetails) { d.Site = "south" }, ""); c != http.StatusConflict {
		t.Errorf("an old form: %d", c)
	}
	before.Site = "east"
	if c := change(func(d *store.DeviceDetails) { d.Address = "198.51.100.1:2222" }, "another secret"); c != http.StatusNoContent {
		t.Errorf("another address with the password: %d", c)
	}
	for _, path := range []string{"/api/admin/devices?find=r9", "/api/admin/changes?find=r9"} {
		w := do(s, "GET", path, nil, ada)
		if b := w.Body.String(); w.Code != http.StatusOK || !strings.Contains(b, "198.51.100.1:2222") || strings.Contains(b, "secret") || strings.Contains(b, "sealed") {
			t.Errorf("%s: %d %s", path, w.Code, b)
		}
	}
}

func TestTurningOffADevice(t *testing.T) {
	t.Parallel()
	s := newServer(t)
	storetest.Grant(t, s.db, "alice", "router1", 30)
	ada := as(s, "ada")
	expect(t, "turn off", do(s, "POST", "/api/admin/devices/router1/turn-off", nil, ada), http.StatusNoContent)
	if g, _ := s.db.ActiveGrant(context.Background(), "alice", "router1"); g != nil || s.dir.Device("router1") != nil {
		t.Error("the device can still be used")
	}
	expect(t, "again", do(s, "POST", "/api/admin/devices/router1/turn-off", nil, ada), http.StatusNotFound)
	expect(t, "turn on", do(s, "POST", "/api/admin/devices/router1/turn-on", nil, ada), http.StatusNoContent)
	if s.dir.Device("router1") == nil {
		t.Error("the device is still off")
	}
}

func upload(s *Server, who func(*http.Request), csv string, more map[string]any) (int, string) {
	body := map[string]any{"csv": csv}
	maps.Copy(body, more)
	w := do(s, "POST", importPath, body, who)
	return w.Code, w.Body.String()
}

func TestImportDevices(t *testing.T) {
	t.Parallel()
	s := newServer(t)
	ada := as(s, "ada")
	check := map[string]any{"check": true}
	add := "\ufeffName;Address;Username;Password;Host key;Owner\r\n" +
		"r1;192.0.2.11;gw; se\"\"cret ;" + hostKey + ";North\r\n"
	add = strings.Replace(add, ` se""cret `, `" se""cret "`, 1) + "r2;192.0.2.12;gw;x;" + hostKey + ";\r\n;;;;;\r\n"
	code, body := upload(s, ada, add, check)
	if code != http.StatusOK || !strings.Contains(body, `"added":2,"changed":0,"unchanged":0,"wrong":0`) || s.dir.Device("r1") != nil {
		t.Fatalf("check: %d %s", code, body)
	}
	if code, body := upload(s, ada, add, map[string]any{"added": 1}); code != http.StatusConflict || s.dir.Device("r1") != nil {
		t.Errorf("not what was agreed: %d %s", code, body)
	}
	if code, body := upload(s, ada, add, map[string]any{"added": 2}); code != http.StatusNoContent {
		t.Fatalf("import: %d %s", code, body)
	}
	if d := s.dir.Device("r1"); d == nil || d.Owner != "North" || s.dir.Device("router1") == nil {
		t.Errorf("got %+v", d)
	}

	// Only one column: everything else stays.
	owners := "name,owner\nr1,South\nr2,\n"
	if _, body := upload(s, ada, owners, check); !strings.Contains(body, `"added":0,"changed":1,"unchanged":1,"wrong":0`) {
		t.Errorf("owners: %s", body)
	}
	if code, body := upload(s, ada, owners, map[string]any{"changed": 1}); code != http.StatusNoContent || s.dir.Device("r1").Owner != "South" || len(s.dir.Device("r1").SealedPassword) == 0 {
		t.Errorf("owners: %d %s", code, body)
	}

	// The page shows two imports, and a search shows what they did to r1.
	changes := func(find string) []store.Change {
		return decode[items[store.Change]](t, do(s, "GET", "/api/admin/changes?find="+find, nil, ada)).Items
	}
	if c := changes(""); len(c) < 2 || c[0].Action != "devices_imported" || c[1].Action != "devices_imported" {
		t.Errorf("got %+v", c)
	}
	if c := changes("R1"); len(c) != 2 || c[0].Action != "device_changed" || len(c[0].Fields) != 1 || c[1].Action != "device_added" {
		t.Errorf("got %+v", c)
	}
}

func TestProblemsInAnImport(t *testing.T) {
	t.Parallel()
	s := newServer(t)
	ada := as(s, "ada")
	change(s, func(d *store.Directory) { d.Teams[2].Members = append(d.Teams[2].Members, "ada") }) // South
	check := map[string]any{"check": true}
	good := "name,address,username,password,host_key,owner\nok,192.0.2.1,gw,hidden-word," + hostKey + ",North\n"
	for text, want := range map[string]string{
		"ok,192.0.2.1,gw,hidden-word," + hostKey + ",North": "already in line 2",
		"x,192.0.2.1,gw,hidden-word," + hostKey + ",typo":   "no team",
		"x,192.0.2.1,gw,," + hostKey + ",North":             "Enter the password",
		"x,192.0.2.1,gw,hidden-word,junk,North":             "not an SSH host key",
		"x,192.0.2.1,gw,hidden-word":                        "4 values",
		"x y,192.0.2.1,gw,hidden-word,k,North":              "without spaces",
		`x,"192.0.2.1"5,gw,hidden-word,k,North`:             "quotation marks",
		"router1,192.0.2.66,gw,," + hostKey + ",North":      "password again",
	} {
		code, body := upload(s, ada, good+text+"\n", check)
		if code != http.StatusOK || !strings.Contains(body, want) || !strings.Contains(body, `"line":3`) || !strings.Contains(body, `"wrong":1`) || strings.Contains(body, "hidden-word") {
			t.Errorf("%s: %d %s", want, code, body)
		}
		if code, _ := upload(s, ada, good+text+"\n", map[string]any{"added": 1}); code != http.StatusConflict {
			t.Errorf("%s: imported with %d", want, code)
		}
	}
	for name, text := range map[string]string{
		"empty": "", "only columns": "name,owner\n", "unknown column": "name,hidden-word\nx,y\n", "repeated column": "name,name\nx,y\n",
		"no names": "owner\nNorth\n", "too many": "name\n" + strings.Repeat("x\n", maxImportRows+1),
	} {
		if code, body := upload(s, ada, text, check); code != http.StatusBadRequest || strings.Contains(body, "hidden-word") {
			t.Errorf("%s: %d %s", name, code, body)
		}
	}
	if code, _ := upload(s, ada, strings.Repeat("x", maxImport), check); code != http.StatusRequestEntityTooLarge {
		t.Errorf("a very large file: %d", code)
	}
	if s.dir.Device("ok") != nil {
		t.Error("a part of a wrong file was imported")
	}
	// Nobody makes themselves the one who decides.
	change(s, func(d *store.Directory) { d.Devices[0].HostKey = hostKey })
	if _, body := upload(s, ada, "name,owner\nrouter1,South\n", check); !strings.Contains(body, "You are in this team") {
		t.Errorf("own team: %s", body)
	}
	before := managed(t, s, "router1").DeviceDetails
	after := before
	after.Owner = "South"
	if err := s.db.SaveDevice(context.Background(), "ada", store.DeviceChange{Name: "router1", Before: &before, After: after}); err != store.ErrOwnTeam {
		t.Errorf("got %v", err)
	}
}

func TestLargestImport(t *testing.T) {
	t.Parallel()
	s := newServer(t)
	var b strings.Builder
	b.WriteString("name,address,username,password,host_key\n")
	for i := range maxImportRows {
		fmt.Fprintf(&b, "d%d,192.0.2.1,gw,x,%s\n", i, hostKey)
	}
	if code, body := upload(s, as(s, "ada"), b.String(), map[string]any{"added": maxImportRows}); code != http.StatusNoContent || len(s.dir.Devices()) != maxImportRows+1 {
		t.Errorf("%d %s, %d devices", code, body, len(s.dir.Devices()))
	}
}
