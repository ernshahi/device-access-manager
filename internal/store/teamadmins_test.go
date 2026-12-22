package store_test

import (
	"testing"

	"device-access-manager/internal/store"
	"device-access-manager/internal/storetest"
)

// Tina is the admin of North, which owns r1. South owns r2, and Security covers
// all devices.
func teamAdmin(t *testing.T) (*store.Store, string) {
	t.Helper()
	db, url := storetest.New(t)
	person := func(name string, roles ...store.Role) store.User { return store.User{Name: name, Roles: roles} }
	device := func(name, owner string) store.Device {
		return store.Device{Name: name, Owner: owner, Address: "192.0.2.1:22", Username: "gw", HostKey: "k", SealedPassword: []byte{1}}
	}
	err := db.Import(t.Context(), store.Directory{
		Users: []store.User{person("ada", store.RoleAdmin), person("tina"), person("paul", store.RoleApprover), person("sue"), person("bob")},
		Teams: []store.Team{
			{Name: "North", Members: []string{"tina", "sue"}, Admins: []string{"tina", "sue"}},
			{Name: "South", Members: []string{"bob"}},
			{Name: "Security", Members: []string{"tina"}, Admins: []string{"tina"}, AllDevices: true},
		},
		Devices: []store.Device{device("r1", "North"), device("r2", "South"), device("r3", "")},
	}, true)
	if err != nil {
		t.Fatal(err)
	}
	return db, url
}

func TestTeamAdminsManageOnlyTheirDevices(t *testing.T) {
	t.Parallel()
	db, _ := teamAdmin(t)
	ctx := t.Context()
	details := func(owner, site string) store.DeviceDetails {
		return store.DeviceDetails{Owner: owner, Site: site, Address: "192.0.2.1:22", Username: "gw", HostKey: "k"}
	}
	before := func(owner string) *store.DeviceDetails { d := details(owner, ""); return &d }
	for name, c := range map[string]struct {
		by     string
		change store.DeviceChange
		want   error
	}{
		"another team's device":  {"tina", store.DeviceChange{Name: "r2", Before: before("South"), After: details("South", "x")}, store.ErrOtherTeam},
		"take one over":          {"tina", store.DeviceChange{Name: "r2", Before: before("South"), After: details("North", "")}, store.ErrOtherTeam},
		"take one without owner": {"tina", store.DeviceChange{Name: "r3", Before: before(""), After: details("North", "")}, store.ErrOtherTeam},
		"give one away":          {"tina", store.DeviceChange{Name: "r1", Before: before("North"), After: details("South", "")}, store.ErrOtherTeam},
		"leave one without":      {"tina", store.DeviceChange{Name: "r1", Before: before("North"), After: details("", "")}, store.ErrOtherTeam},
		"add for another team":   {"tina", store.DeviceChange{Name: "r8", After: details("South", ""), SealedPassword: []byte{1}}, store.ErrOtherTeam},
		"add without owner":      {"tina", store.DeviceChange{Name: "r8", After: details("", ""), SealedPassword: []byte{1}}, store.ErrOtherTeam},
		"not a team admin":       {"bob", store.DeviceChange{Name: "r2", Before: before("South"), After: details("South", "x")}, store.ErrNotAdmin},
	} {
		if err := db.SaveDevice(ctx, c.by, c.change); err != c.want {
			t.Errorf("%s: got %v", name, err)
		}
		if err := db.ImportDevices(ctx, c.by, []store.DeviceChange{c.change}); err != c.want {
			t.Errorf("import, %s: got %v", name, err)
		}
	}
	if err := db.TurnOffDevice(ctx, "tina", "r2"); err != store.ErrOtherTeam {
		t.Errorf("turn off: got %v", err)
	}
	for name, err := range map[string]error{
		"change":   db.SaveDevice(ctx, "tina", store.DeviceChange{Name: "r1", Before: before("North"), After: details("North", "x")}),
		"add":      db.SaveDevice(ctx, "tina", store.DeviceChange{Name: "r9", After: details("North", ""), SealedPassword: []byte{1}}),
		"turn off": db.TurnOffDevice(ctx, "tina", "r9"),
		"turn on":  db.TurnOnDevice(ctx, "tina", "r9"),
	} {
		if err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	found, total, err := db.FindDevices(ctx, "", []string{"North"}, 10)
	if err != nil || total != 2 || len(found) != 2 {
		t.Errorf("got %+v, %d, %v", found, total, err)
	}
	if _, total, _ := db.FindDevices(ctx, "", []string{}, 10); total != 0 {
		t.Errorf("no teams, but %d devices", total)
	}

	// At once, also for a form that is still open.
	if err := db.SetTeamAdmin(ctx, "ada", "North", "tina", false); err != nil {
		t.Fatal(err)
	}
	if err := db.TurnOffDevice(ctx, "tina", "r1"); err != store.ErrOtherTeam {
		t.Errorf("afterwards: got %v", err)
	}
}

func TestTeamAdminsManageOnlyTheirMembers(t *testing.T) {
	t.Parallel()
	db, _ := teamAdmin(t)
	ctx := t.Context()
	for name, c := range map[string]struct{ got, want error }{
		"another team":          {db.AddMember(ctx, "tina", "South", "paul"), store.ErrOtherTeam},
		"team for all devices":  {db.AddMember(ctx, "tina", "Security", "paul"), store.ErrCoversAll},
		"themselves":            {db.RemoveMember(ctx, "tina", "North", "tina"), store.ErrOwnAccount},
		"another team admin":    {db.RemoveMember(ctx, "tina", "North", "sue"), store.ErrOnlyAdmins},
		"choose a team admin":   {db.SetTeamAdmin(ctx, "tina", "North", "sue", false), store.ErrOnlyAdmins},
		"nobody":                {db.AddMember(ctx, "tina", "North", "nobody"), store.ErrNotFound},
		"already in it":         {db.AddMember(ctx, "tina", "North", "sue"), store.ErrAlreadyInIt},
		"not in it":             {db.RemoveMember(ctx, "tina", "North", "bob"), store.ErrNotInTeam},
		"not a team admin":      {db.AddMember(ctx, "bob", "South", "paul"), store.ErrNotAdmin},
		"admin outside of team": {db.SetTeamAdmin(ctx, "ada", "South", "paul", true), store.ErrNotInTeam},
		"no such team":          {db.AddMember(ctx, "ada", "West", "paul"), store.ErrNoTeam},
		"people":                {db.TurnOff(ctx, "tina", "bob"), store.ErrNotAdmin},
		"teams":                 {db.ChangeTeam(ctx, "tina", "North", "North", false, true), store.ErrNotAdmin},
		"add":                   {db.AddMember(ctx, "tina", "North", "paul"), nil},
		"remove":                {db.RemoveMember(ctx, "tina", "North", "paul"), nil},
	} {
		if c.got != c.want {
			t.Errorf("%s: got %v, want %v", name, c.got, c.want)
		}
	}
	c, err := db.Changes(ctx, "paul", 10)
	if err != nil || len(c) != 2 || c[0].Action != "member_removed" || c[1].Action != "member_added" || c[1].By != "tina" || c[1].Fields[0].To != "North" {
		t.Errorf("got %+v, %v", c, err)
	}

	// A change of someone's other details keeps this.
	before := store.PersonDetails{Teams: []string{"North", "Security"}}
	if err := db.ChangePerson(ctx, "ada", "tina", before, store.PersonDetails{Teams: []string{"North", "South"}}); err != nil {
		t.Fatal(err)
	}
	d, _, err := db.Directory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, team := range d.Teams {
		want := 0
		if team.Name == "North" {
			want = 2
		}
		if len(team.Admins) != want {
			t.Errorf("%s has the admins %v", team.Name, team.Admins)
		}
	}
	if err := db.TurnOff(ctx, "ada", "tina"); err != nil {
		t.Fatal(err)
	}
	if err := db.TurnOffDevice(ctx, "tina", "r1"); err != store.ErrNotAdmin {
		t.Errorf("turned off: got %v", err)
	}
}
