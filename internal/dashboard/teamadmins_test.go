package dashboard

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	"device-access-manager/internal/gateway"
	"device-access-manager/internal/store"
)

func TestTeamAdmin(t *testing.T) {
	t.Parallel()
	s := newServer(t)
	change(s, func(d *store.Directory) {
		hash := d.Users[0].PasswordHash
		d.Users = append(d.Users, gateway.User{Name: "tina", PasswordHash: hash})
		for i := range d.Teams {
			if d.Teams[i].Name == "North" {
				d.Teams[i].Members = append(slices.Clone(d.Teams[i].Members), "tina")
			}
		}
		other := d.Devices[0]
		other.Name, other.Owner = "router2", "South"
		d.Devices = append(slices.Clone(d.Devices), other)
	})
	ada := as(s, "ada")
	expect(t, "make team admin", do(s, "POST", "/api/admin/teams/set-admin", memberForm{"North", "tina", true}, ada), http.StatusNoContent)
	tina := as(s, "tina") // who has no other role

	if me := decode[map[string]any](t, do(s, "GET", "/api/me", nil, tina)); len(me["roles"].([]any)) != 1 || me["roles"].([]any)[0] != "team_admin" {
		t.Errorf("got %v", me)
	}
	teams := decode[items[store.TeamInfo]](t, do(s, "GET", "/api/admin/teams", nil, tina)).Items
	if len(teams) != 1 || teams[0].Name != "North" || !slices.Equal(teams[0].Admins, []string{"tina"}) {
		t.Errorf("got %+v", teams)
	}
	devices := decode[items[store.ManagedDevice]](t, do(s, "GET", "/api/admin/devices", nil, tina)).Items
	if len(devices) != 1 || devices[0].Name != "router1" {
		t.Errorf("got %+v", devices)
	}
	if w := do(s, "GET", "/api/admin/teams/candidates?find=sam", nil, tina); !strings.Contains(w.Body.String(), `"items":[{"name":"sam","roles":["approver"]}]`) {
		t.Errorf("got %s", w.Body)
	}

	for _, path := range []string{"/api/admin/people", "/api/admin/changes"} {
		expect(t, path, do(s, "GET", path, nil, tina), http.StatusForbidden)
	}
	for _, path := range []string{"/api/admin/people", "/api/admin/people/alice/password", "/api/admin/teams", "/api/admin/teams/change", "/api/admin/teams/remove",
		"/api/admin/teams/set-admin", "/api/admin/devices/router2/turn-off"} {
		expect(t, path, do(s, "POST", path, memberForm{"North", "alice", true}, tina), http.StatusForbidden)
	}
	for _, path := range []string{"/api/admin/teams/add-member", "/api/admin/teams/remove-member"} {
		expect(t, path+" of another team", do(s, "POST", path, memberForm{Team: "South", Name: "petra"}, tina), http.StatusForbidden)
	}
	expect(t, "add a member", do(s, "POST", "/api/admin/teams/add-member", memberForm{Team: "North", Name: "sam"}, tina), http.StatusNoContent)
	if !s.dir.Owns("sam", "router1") {
		t.Error("the new approver does not decide")
	}
	expect(t, "remove them", do(s, "POST", "/api/admin/teams/remove-member", memberForm{Team: "North", Name: "sam"}, tina), http.StatusNoContent)
	expect(t, "turn off", do(s, "POST", "/api/admin/devices/router1/turn-off", nil, tina), http.StatusNoContent)
	expect(t, "turn on", do(s, "POST", "/api/admin/devices/router1/turn-on", nil, tina), http.StatusNoContent)

	key := publicKey
	check := func(csv string) importResult {
		return decode[importResult](t, do(s, "POST", importPath, map[string]any{"csv": csv, "check": true}, tina))
	}
	got := check("name,site\nrouter2,x\n")
	if got.Wrong != 1 || got.Problems[0].Text != "router2 belongs to another team." {
		t.Errorf("got %+v", got)
	}
	header := "name,address,username,password,host_key,owner\n"
	if got = check(header + "r8,192.0.2.8,gw,pw," + key + ",South\n"); got.Wrong != 1 {
		t.Errorf("got %+v", got)
	}
	csv := header + "r9,192.0.2.9,gw,pw," + key + ",\n" // without an owner, it is theirs
	if got = check(csv); got.Added != 1 || got.Wrong != 0 {
		t.Errorf("got %+v", got)
	}
	expect(t, "import", do(s, "POST", importPath, map[string]any{"csv": csv, "added": 1}, tina), http.StatusNoContent)
	if d := s.dir.Device("r9"); d == nil || d.Owner != "North" {
		t.Errorf("got %+v", d)
	}

	expect(t, "not any more", do(s, "POST", "/api/admin/teams/set-admin", memberForm{"North", "tina", false}, ada), http.StatusNoContent)
	expect(t, "afterwards", do(s, "GET", "/api/admin/devices", nil, tina), http.StatusUnauthorized)
}
