package store_test

import (
	"sync"
	"testing"
	"time"

	"device-access-manager/internal/store"
	"device-access-manager/internal/storetest"
)

// withAdmins has the administrators ada and adam, and everyone in exampleDirectory.
func withAdmins(t *testing.T) (*store.Store, string) {
	t.Helper()
	s, url := storetest.New(t)
	d := exampleDirectory()
	admin := []store.Role{store.RoleAdmin}
	d.Users = append(d.Users, store.User{Name: "ada", Roles: admin}, store.User{Name: "adam", Roles: admin})
	d.Teams[1].Members = append(d.Teams[1].Members, "ada")
	want(t, s.Import(ctx, d, false), nil)
	return s, url
}

func getPerson(t *testing.T, s *store.Store, name string) store.Person {
	t.Helper()
	p, err := s.Person(ctx, name)
	if err != nil {
		t.Fatal(name, err)
	}
	return *p
}

func TestManagingPeople(t *testing.T) {
	t.Parallel()
	s, _ := withAdmins(t)
	d := store.PersonDetails{Roles: []store.Role{store.RoleEngineer}, Teams: []string{"North"}, CompanyID: "9"}
	want(t, s.AddPerson(ctx, "ada", "nils", d, "hash", time.Hour), nil)
	if p := getPerson(t, s, "nils"); !p.HasPassword || p.PasswordExpires == nil || len(p.Teams) != 1 {
		t.Errorf("got %+v", p)
	}
	want(t, s.AddPerson(ctx, "ada", "nils", d, "", 0), store.ErrNameTaken)
	want(t, s.AddPerson(ctx, "ada", "nora", d, "", 0), store.ErrCompanyTaken)
	want(t, s.AddPerson(ctx, "ada", "nora", store.PersonDetails{Teams: []string{"typo"}}, "", 0), store.ErrNoTeam)

	before := d
	d.Roles, d.Teams = []store.Role{store.RoleOperator, store.RoleEngineer}, nil
	want(t, s.ChangePerson(ctx, "ada", "nils", before, d), nil)
	c, err := s.Changes(ctx, "", 10)
	if err != nil || c[0].By != "ada" || c[0].Action != "person_changed" || c[0].Subject != "nils" || len(c[0].Fields) != 2 ||
		c[0].Fields[0] != (store.Field{Name: "Roles", From: "engineer", To: "engineer, operator"}) {
		t.Errorf("%v, got %+v", err, c)
	}
	found, total, err := s.FindPeople(ctx, "OPER", 1)
	if err != nil || total != 2 || len(found) != 1 || found[0].Name != "nils" {
		t.Errorf("%v, %d, %+v", err, total, found)
	}
}

func TestOnlyAdminsManageAndNotThemselves(t *testing.T) {
	t.Parallel()
	s, _ := withAdmins(t)
	want(t, s.TurnOff(ctx, "paul", "alice"), store.ErrNotAdmin)
	want(t, s.AddTeam(ctx, "nobody", "West", false), store.ErrNotAdmin)

	own := store.PersonDetails{Roles: []store.Role{store.RoleAdmin}, Teams: []string{"North"}}
	want(t, s.ChangePerson(ctx, "ada", "ada", own, own), nil) // nothing changes
	before := own
	own.Teams = []string{"North", "All"}
	want(t, s.ChangePerson(ctx, "ada", "ada", before, own), store.ErrOwnAccount)
	want(t, s.ChangePerson(ctx, "ada", "ada", before, store.PersonDetails{Roles: []store.Role{store.RoleAdmin, store.RoleApprover}, Teams: []string{"North"}}), store.ErrOwnAccount)
	want(t, s.TurnOff(ctx, "ada", "ada"), store.ErrOwnAccount)
	want(t, s.ResetPassword(ctx, "ada", "ada", "x", time.Hour), store.ErrOwnAccount)
	want(t, s.ChangeTeam(ctx, "ada", "North", "North", false, true), store.ErrOwnAccount)
	want(t, s.ChangeTeam(ctx, "adam", "North", "Far north", false, true), nil)

	// Two administrators who turn each other off at once: one remains.
	var wg sync.WaitGroup
	for _, v := range [][2]string{{"ada", "adam"}, {"adam", "ada"}} {
		wg.Go(func() { s.TurnOff(ctx, v[0], v[1]) })
	}
	wg.Wait()
	if off := (getPerson(t, s, "ada").TurnedOff != nil) == (getPerson(t, s, "adam").TurnedOff != nil); off {
		t.Error("not exactly one administrator is left")
	}
}

func TestTurningOffTakesEverything(t *testing.T) {
	t.Parallel()
	s, _ := withAdmins(t)
	storetest.Grant(t, s, "alice", "router1", 30)
	waiting := ask(t, s, "alice", "router2")
	want(t, s.StartWebSession(ctx, "token", "alice", store.Credential{CompanyID: "1"}, time.Hour), nil)
	want(t, s.TurnOff(ctx, "ada", "alice"), nil)
	if v, err := s.WebSession(ctx, "token"); v != nil || err != nil {
		t.Errorf("still signed in: %v, %v", v, err)
	}
	want(t, s.StartWebSession(ctx, "again", "alice", store.Credential{CompanyID: "1"}, time.Hour), store.ErrNotFound)
	want(t, s.Approve(ctx, waiting, "paul"), store.ErrTurnedOff)
	want(t, s.TurnOn(ctx, "ada", "alice"), nil)
	if hasAccess(t, s, "alice", "router1") {
		t.Error("the access came back")
	}
	if p := getPerson(t, s, "alice"); p.TurnedOff != nil || len(p.Roles) != 1 || len(p.Teams) != 1 {
		t.Errorf("got %+v", p)
	}
}

func TestPasswords(t *testing.T) {
	t.Parallel()
	s, _ := withAdmins(t)
	signIn := func() {
		want(t, s.StartWebSession(ctx, "token", "paul", store.Credential{CompanyID: "2"}, time.Hour), nil)
	}
	signedOut := func(after string) {
		t.Helper()
		if v, _ := s.WebSession(ctx, "token"); v != nil {
			t.Errorf("still signed in after %s", after)
		}
	}
	signIn()
	want(t, s.ResetPassword(ctx, "ada", "paul", "temporary", time.Hour), nil)
	signedOut("a reset")
	signIn()
	want(t, s.ChangeOwnPassword(ctx, "paul", "hash", "mine"), store.ErrPassword)
	want(t, s.ChangeOwnPassword(ctx, "paul", "temporary", "mine"), nil)
	signedOut("a change")
	if p := getPerson(t, s, "paul"); p.PasswordExpires != nil {
		t.Error("their own password still expires")
	}
}

func TestTeamsAndImportsAfterwards(t *testing.T) {
	t.Parallel()
	s, url := withAdmins(t)
	want(t, s.Import(ctx, exampleDirectory(), false), nil) // nothing was changed in the web app yet
	want(t, s.MakeAdmin(ctx, "paul"), nil)
	want(t, s.AddTeam(ctx, "paul", "West", false), nil)
	want(t, s.AddTeam(ctx, "paul", "West", false), store.ErrNameTaken)
	want(t, s.ChangeTeam(ctx, "paul", "West", "North", false, false), store.ErrNameTaken)
	want(t, s.ChangeTeam(ctx, "paul", "typo", "x", false, false), store.ErrNoTeam)
	want(t, s.RemoveTeam(ctx, "paul", "North"), nil)
	teams, err := s.Teams(ctx)
	if err != nil || len(teams) != 2 {
		t.Errorf("%v, %+v", err, teams)
	}
	if d, _ := directory(t, s); d.Devices[0].Owner != "" {
		t.Errorf("owned by a team that is gone: %+v", d.Devices[0])
	}
	want(t, s.Import(ctx, exampleDirectory(), false), store.ErrChangedOnPage)
	want(t, s.Import(ctx, store.Directory{Devices: exampleDirectory().Devices[1:]}, false), nil)
	want(t, s.Import(ctx, exampleDirectory(), true), nil)

	c, _ := s.Changes(ctx, "", 1)
	if err := storetest.TryExec(url, `DELETE FROM changes`); err == nil || len(c) != 1 || c[0].Action != "imported" {
		t.Errorf("the record can be changed: %v, %+v", err, c)
	}
}

func TestWebSessionsEnd(t *testing.T) {
	t.Parallel()
	s, url := withAdmins(t)
	want(t, s.StartWebSession(ctx, "a", "paul", store.Credential{PasswordHash: "hash"}, time.Hour), nil)
	want(t, s.StartWebSession(ctx, "b", "paul", store.Credential{CompanyID: "2"}, time.Hour), nil)
	if v, err := s.WebSession(ctx, "a"); err != nil || v == nil || *v != (store.WebSession{User: "paul"}) {
		t.Errorf("%v, %v", v, err)
	}
	want(t, s.EndWebSession(ctx, "a"), nil)
	storetest.Exec(t, url, `UPDATE web_sessions SET ends_at = now()`)
	for _, token := range []string{"a", "b", ""} {
		if v, err := s.WebSession(ctx, token); v != nil || err != nil {
			t.Errorf("%q: %v, %v", token, v, err)
		}
	}
}
