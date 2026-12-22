package gateway

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"device-access-manager/internal/store"
	"device-access-manager/internal/storetest"
)

func exampleDirectory(t *testing.T) store.Directory {
	k, _ := newKey(t)
	key := pub(k)
	return store.Directory{
		Users: []User{
			{Name: "nora", Roles: []Role{RoleApprover}},
			{Name: "sven", Roles: []Role{RoleApprover}},
			{Name: "ed", Roles: []Role{RoleEngineer}},
			{Name: "sam", Roles: []Role{RoleApprover}},
			{Name: "lone", Roles: []Role{RoleApprover}},
		},
		Teams: []Team{
			{Name: "North", Members: []string{"nora", "ed"}},
			{Name: "South", Members: []string{"sven"}},
			{Name: "Security", Members: []string{"sam", "ed"}, AllDevices: true},
		},
		Devices: []Device{{Name: "n1", Owner: "North", HostKey: key}, {Name: "s1", Owner: "South", HostKey: key}, {Name: "free", HostKey: key}},
	}
}

func TestWhoMayDecide(t *testing.T) {
	in := exampleDirectory(t)
	c := NewDirectory(in)
	if err := checkDirectory(in); err != nil {
		t.Fatal(err)
	}
	for user, devices := range map[string][]string{
		"nora":   {"n1"},
		"sven":   {"s1"},
		"ed":     {}, // in two teams, but not an approver
		"sam":    {"n1", "s1", "free"},
		"lone":   {}, // an approver without a team
		"nobody": {},
	} {
		for _, d := range []string{"n1", "s1", "free", "unknown", ""} {
			if got, want := c.MayDecide(user, d), slices.Contains(devices, d); got != want {
				t.Errorf("%s on %q: %v, want %v", user, d, got, want)
			}
		}
	}
	if o := c.Owners("n1"); !slices.Equal(o, []string{"nora"}) {
		t.Errorf("owners of n1: %v", o)
	}
	if o := c.Owners("free"); len(o) != 0 {
		t.Errorf("owners of a device without a team: %v", o)
	}
	in.Teams = in.Teams[:2] // no team for all devices any more
	c = NewDirectory(in)
	if c.CanBeDecided("nora", "n1") || !c.CanBeDecided("ed", "n1") || c.CanBeDecided("ed", "free") {
		t.Error("wrong about who can get a decision")
	}
}

func TestMistakesInTeams(t *testing.T) {
	for name, spoil := range map[string]func(*store.Directory){
		"unknown owner":  func(c *store.Directory) { c.Devices[0].Owner = "west" },
		"unknown member": func(c *store.Directory) { c.Teams[0].Members = []string{"typo"} },
		"repeated team":  func(c *store.Directory) { c.Teams[1].Name = "North" },
		"no name":        func(c *store.Directory) { c.Teams[1].Name = " " },
	} {
		d := exampleDirectory(t)
		spoil(&d)
		if checkDirectory(d) == nil {
			t.Errorf("%s was accepted", name)
		}
	}
}

func TestCompanyAccountFindsThePerson(t *testing.T) {
	d := NewDirectory(store.Directory{Users: []User{{Name: "a"}, {Name: "b", CompanyID: "1"}}})
	if d.CompanyUser("1") != "b" || d.CompanyUser("") != "" || d.CompanyUser("2") != "" {
		t.Error("wrong person for a company account")
	}
}

func TestDatabaseDecidesAfterTheFirstStart(t *testing.T) {
	t.Parallel()
	e := start(t, time.Minute, nil)
	if !e.g.dir.HasRole("alice", RoleEngineer) || e.g.dir.Device("router1") == nil {
		t.Fatal("the configuration file was not copied into the database")
	}
	// A file that says something else changes nothing until it is imported.
	other := *e.g.cfg
	other.Users = []User{{Name: "mallory", Roles: []Role{RoleOperator}}}
	other.Devices = nil
	g, err := New(&other, e.db, e.g.log)
	if err != nil {
		t.Fatal(err)
	}
	if g.dir.user("mallory") != nil || g.dir.user("alice") == nil {
		t.Error("the file replaced what was in the database")
	}
	ctx := context.Background()
	if err := Import(ctx, &Config{}, e.db, false); err == nil {
		t.Error("an empty file was imported")
	}
	if err := Import(ctx, &other, e.db, false); err != nil {
		t.Fatal(err)
	}
	// The gateway that is running notices.
	eventually(t, "the import", func() bool { return e.g.dir.user("mallory") != nil && e.g.dir.user("alice") == nil })
}

func TestTurningOffEndsTheSession(t *testing.T) {
	t.Parallel()
	for name, sql := range map[string]string{
		"person": `UPDATE users SET turned_off_at = now() WHERE name = 'alice'`,
		"role":   `UPDATE users SET roles = '{}' WHERE name = 'alice'`,
		"device": `UPDATE devices SET turned_off_at = now() WHERE name = 'router1'`,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := start(t, time.Minute, nil)
			sh := e.shell(t)
			eventually(t, "live session", func() bool { return len(e.live()) == 1 })
			storetest.Exec(t, e.dbURL, sql)
			if err := sh.wait(t, 5*time.Second); err == nil || !strings.Contains(sh.out.String(), "your access was removed") {
				t.Errorf("%v, output: %q", err, sh.out)
			}
			if name == "person" {
				if _, err := e.dial("alice@router1", e.alice); err == nil {
					t.Error("someone who is turned off signed in")
				}
			}
		})
	}
}

func TestImportKeepsThePasswordItIsNotGiven(t *testing.T) {
	t.Parallel()
	e := start(t, time.Minute, nil)
	ctx := context.Background()
	again := *e.g.cfg
	moved := again.Devices[0]
	moved.PasswordFile, moved.Address = "", "192.0.2.7:22"
	again.Devices = []DeviceEntry{moved}
	if err := Import(ctx, &again, e.db, false); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the import", func() bool { return e.g.dir.Device("router1").Address == moved.Address })
	if pw, err := unseal(e.g.cfg.key, e.g.dir.Device("router1")); err != nil || pw != devicePassword {
		t.Errorf("the password was lost: %v", err)
	}
	moved.Name = "router2"
	again.Devices = []DeviceEntry{moved}
	if Import(ctx, &again, e.db, false) == nil {
		t.Error("a new device without a password was imported")
	}
}
