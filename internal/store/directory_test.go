package store_test

import (
	"reflect"
	"testing"

	"device-access-manager/internal/store"
	"device-access-manager/internal/storetest"
)

func directory(t *testing.T, s *store.Store) (store.Directory, int64) {
	t.Helper()
	d, v, err := s.Directory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	return d, v
}

func exampleDirectory() store.Directory {
	return store.Directory{
		Users: []store.User{
			{Name: "alice", Roles: []store.Role{store.RoleEngineer}, AuthorizedKey: "key", CompanyID: "1"},
			{Name: "paul", Roles: []store.Role{store.RoleApprover, store.RoleOperator}, PasswordHash: "hash", CompanyID: "2"},
		},
		Teams: []store.Team{{Name: "All", Members: []string{}, AllDevices: true, Admins: []string{}}, {Name: "North", Members: []string{"alice", "paul"}, Admins: []string{"paul"}}},
		Devices: []store.Device{
			{Name: "router1", Vendor: "Cisco", Site: "north", Owner: "North", Address: "192.0.2.1:22", Username: "gw", SealedPassword: []byte{1, 0, 255}, HostKey: "hk"},
			{Name: "router2", Address: "192.0.2.2:22", Username: "gw", SealedPassword: []byte{1, 0, 255}, HostKey: "hk"},
		},
	}
}

func TestDirectoryIsSavedAndReplaced(t *testing.T) {
	t.Parallel()
	s, _ := storetest.New(t)
	first := exampleDirectory()
	if saved, err := s.FirstDirectory(ctx, first); !saved || err != nil {
		t.Fatalf("first: %v, %v", saved, err)
	}
	got, v1 := directory(t, s)
	if !reflect.DeepEqual(got, first) {
		t.Fatalf("got %+v\nwant %+v", got, first)
	}
	if saved, err := s.FirstDirectory(ctx, store.Directory{}); saved || err != nil {
		t.Fatalf("saved a second time: %v, %v", saved, err)
	}

	// Alice and router2 go away, her company account moves to paul, and North
	// is no more, so router1 has no owner.
	second := store.Directory{
		Users:   []store.User{{Name: "paul", Roles: []store.Role{}, CompanyID: "1"}},
		Teams:   []store.Team{{Name: "South", Members: []string{"paul"}, Admins: []string{}}},
		Devices: []store.Device{{Name: "router1", Address: "192.0.2.9:22", Username: "gw", SealedPassword: []byte{1, 0, 255}, HostKey: "hk"}},
	}
	want(t, s.Import(ctx, second, false), nil)
	got, v2 := directory(t, s)
	if !reflect.DeepEqual(got, second) || v2 == v1 {
		t.Fatalf("version %d then %d, got %+v", v1, v2, got)
	}

	// They can come back.
	want(t, s.Import(ctx, first, false), nil)
	if got, _ = directory(t, s); !reflect.DeepEqual(got, first) {
		t.Fatalf("got %+v", got)
	}
}

func TestBadDirectoryChangesNothing(t *testing.T) {
	t.Parallel()
	s, _ := storetest.New(t)
	want(t, s.Import(ctx, exampleDirectory(), false), nil)
	for name, spoil := range map[string]func(*store.Directory){
		"unknown role":     func(d *store.Directory) { d.Users[0].Roles = []store.Role{"boss"} },
		"path in name":     func(d *store.Directory) { d.Devices[0].Name = "../x" },
		"repeated person":  func(d *store.Directory) { d.Users[1].Name = "alice" },
		"repeated account": func(d *store.Directory) { d.Users[1].CompanyID = "1" },
		"unknown member":   func(d *store.Directory) { d.Teams[1].Members = []string{"typo"} },
		"unknown owner":    func(d *store.Directory) { d.Devices[0].Owner = "West" },
	} {
		d := exampleDirectory()
		spoil(&d)
		if s.Import(ctx, d, false) == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	if got, _ := directory(t, s); !reflect.DeepEqual(got, exampleDirectory()) {
		t.Errorf("got %+v", got)
	}
}

func TestEveryDirectoryChangeIsNoticed(t *testing.T) {
	t.Parallel()
	s, url := storetest.New(t)
	want(t, s.Import(ctx, exampleDirectory(), false), nil)
	for _, sql := range []string{
		`UPDATE users SET turned_off_at = now() WHERE name = 'alice'`,
		`UPDATE teams SET name = 'Far north' WHERE name = 'North'`,
		`DELETE FROM team_members`,
		`UPDATE devices SET turned_off_at = now() WHERE name = 'router2'`,
	} {
		_, before := directory(t, s)
		storetest.Exec(t, url, sql)
		if after, err := s.DirectoryVersion(ctx); err != nil || after == before {
			t.Errorf("not noticed: %s (%v)", sql, err)
		}
	}
	d, _ := directory(t, s)
	if len(d.Users) != 1 || len(d.Devices) != 1 || d.Devices[0].Owner != "Far north" {
		t.Errorf("got %+v", d)
	}
}

func TestImportLeavesOutListsAlone(t *testing.T) {
	t.Parallel()
	s, _ := storetest.New(t)
	all := exampleDirectory()
	want(t, s.Import(ctx, all, false), nil)
	want(t, s.Import(ctx, store.Directory{Devices: all.Devices[:1]}, false), nil)
	want(t, s.Import(ctx, store.Directory{Users: all.Users[:1], Teams: []store.Team{{Name: "North"}}}, false), nil)
	got, _ := directory(t, s)
	if len(got.Users) != 1 || len(got.Teams) != 1 || len(got.Devices) != 1 || got.Devices[0].Owner != "North" {
		t.Errorf("got %+v", got)
	}
}
