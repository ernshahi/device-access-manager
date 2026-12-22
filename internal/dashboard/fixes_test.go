package dashboard

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"

	"device-access-manager/internal/store"
)

func TestPasswordChecksTakeTurns(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := &Server{checking: make(chan struct{}, 1)}
		free, ok := s.checkingPassword(t.Context())
		if !ok {
			t.Fatal("the first one had to wait")
		}
		if _, ok := s.checkingPassword(t.Context()); ok {
			t.Error("two at the same time")
		}
		free()
		if _, ok := s.checkingPassword(t.Context()); !ok {
			t.Error("no turn after the first one was done")
		}
	})
}

func TestImpossibleNamesAreNotCounted(t *testing.T) {
	t.Parallel()
	s := newServer(t)
	expect(t, "long name", login(s, strings.Repeat("x", 5000), "x"), http.StatusUnauthorized)
	if len(s.failures) != 0 {
		t.Error("the name is kept in memory")
	}
}

func TestDevicesToAskFor(t *testing.T) {
	t.Parallel()
	s := newServer(t)
	change(s, func(d *store.Directory) {
		for i := range 60 {
			v := d.Devices[0]
			v.Name = fmt.Sprintf("a-router1-%d", i)
			d.Devices = append(d.Devices, v)
		}
	})
	alice := as(s, "alice")
	type list struct {
		Total int
		Items []deviceInfo
	}
	if l := decode[list](t, do(s, "GET", "/api/devices?find=ROUTER1", nil, alice)); l.Total != 61 || len(l.Items) != maxDevices || l.Items[0].Name != "router1" {
		t.Errorf("%d of %d, first %+v", len(l.Items), l.Total, l.Items[0])
	}
	if l := decode[list](t, do(s, "GET", "/api/devices?find=nothing", nil, alice)); l.Total != 0 || l.Items == nil {
		t.Errorf("got %+v", l)
	}
}

func TestOldFormGetsAnExplanation(t *testing.T) {
	t.Parallel()
	s := newServer(t)
	ada := as(s, "ada")
	body := map[string]any{"roles": []string{"operator"}, "teams": []string{"North"}}
	expect(t, "without what was there", do(s, "POST", "/api/admin/people/alice", body, ada), http.StatusBadRequest)
	body["before"] = map[string]any{"roles": []string{"approver"}, "teams": []string{"North"}}
	expect(t, "with something old", do(s, "POST", "/api/admin/people/alice", body, ada), http.StatusConflict)
}
