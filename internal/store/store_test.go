package store_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"device-access-manager/internal/store"
	"device-access-manager/internal/storetest"
)

func TestMain(m *testing.M) { storetest.Main(m) }

var ctx = context.Background()

func ask(t *testing.T, s *store.Store, user, device string) int64 {
	t.Helper()
	if err := s.CreateRequest(ctx, user, device, 30, "fix a link"); err != nil {
		t.Fatal(err)
	}
	return latest(t, s, user).ID
}

func latest(t *testing.T, s *store.Store, user string) store.Request {
	t.Helper()
	rs, err := s.MyRequests(ctx, user)
	if err != nil || len(rs) == 0 {
		t.Fatalf("%d requests, %v", len(rs), err)
	}
	return rs[0]
}

func want(t *testing.T, got, want error) {
	t.Helper()
	if !errors.Is(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

func hasAccess(t *testing.T, s *store.Store, user, device string) bool {
	t.Helper()
	g, err := s.ActiveGrant(ctx, user, device)
	if err != nil {
		t.Fatal(err)
	}
	return g != nil
}

func TestApproveThenRemove(t *testing.T) {
	t.Parallel()
	s, _ := storetest.New(t)
	id := ask(t, s, "alice", "router1")
	want(t, s.CreateRequest(ctx, "alice", "router1", 30, "again"), store.ErrDuplicate)
	want(t, s.Approve(ctx, id, "alice"), store.ErrOwnRequest)
	want(t, s.Deny(ctx, id, "alice", ""), store.ErrOwnRequest)
	if hasAccess(t, s, "alice", "router1") {
		t.Fatal("access before approval")
	}
	want(t, s.Approve(ctx, id, "paul"), nil)
	want(t, s.Approve(ctx, id, "paul"), store.ErrNotPending)
	want(t, s.CancelRequest(ctx, id, "alice"), store.ErrNotPending)
	r := latest(t, s, "alice")
	if left := time.Until(*r.Ends); r.Status != "active" || r.DecidedBy != "paul" || left < 29*time.Minute || left > 31*time.Minute {
		t.Errorf("got %+v", r)
	}
	if !hasAccess(t, s, "alice", "router1") || hasAccess(t, s, "alice", "router2") || hasAccess(t, s, "bob", "router1") {
		t.Error("access is not exactly what was approved")
	}
	// A second approval overlaps; removing takes away both.
	want(t, s.Approve(ctx, ask(t, s, "alice", "router1"), "paul"), nil)
	want(t, s.RemoveAccess(ctx, "alice", "router1", "olivia"), nil)
	want(t, s.RemoveAccess(ctx, "alice", "router1", "olivia"), store.ErrNoAccess)
	if hasAccess(t, s, "alice", "router1") {
		t.Error("access remains after removal")
	}
	if r := latest(t, s, "alice"); r.Status != "removed" || r.RemovedBy != "olivia" {
		t.Errorf("got %+v", r)
	}
	if by, err := s.Removed(ctx, []int64{1, 2, 99}); err != nil || len(by) != 2 || by[1] != "olivia" {
		t.Errorf("got %v, %v", by, err)
	}
}

func TestDenyAndCancel(t *testing.T) {
	t.Parallel()
	s, _ := storetest.New(t)
	id := ask(t, s, "alice", "router1")
	want(t, s.CancelRequest(ctx, id, "bob"), store.ErrNotPending) // not theirs
	want(t, s.Deny(ctx, id, "paul", "use router2"), nil)
	if r := latest(t, s, "alice"); r.Status != "denied" || r.Note != "use router2" {
		t.Errorf("got %+v", r)
	}
	id = ask(t, s, "alice", "router1")
	want(t, s.CancelRequest(ctx, id, "alice"), nil)
	want(t, s.Approve(ctx, id, "paul"), store.ErrNotPending)
	want(t, s.Approve(ctx, 999, "paul"), store.ErrNotPending)
	if hasAccess(t, s, "alice", "router1") {
		t.Error("access without approval")
	}
}

func TestTimeRunsOut(t *testing.T) {
	t.Parallel()
	s, url := storetest.New(t)
	storetest.Grant(t, s, "alice", "router1", 30)
	storetest.Exec(t, url, `UPDATE grants SET starts_at = starts_at - interval '1 hour', ends_at = ends_at - interval '1 hour'`)
	if hasAccess(t, s, "alice", "router1") || latest(t, s, "alice").Status != "ended" {
		t.Error("access after its end")
	}
	// A request nobody answered cannot be approved a day later.
	id := ask(t, s, "bob", "router1")
	storetest.Exec(t, url, `UPDATE requests SET created_at = created_at - interval '25 hours'`)
	want(t, s.Approve(ctx, id, "paul"), store.ErrNotPending)
	if p, _ := s.PendingRequests(ctx, true, nil); len(p) != 0 || latest(t, s, "bob").Status != "unanswered" {
		t.Error("the old request is still waiting")
	}
	ask(t, s, "bob", "router1") // and it does not block a new one
}

func TestOnlyOneDecisionCounts(t *testing.T) {
	t.Parallel()
	s, _ := storetest.New(t)
	id := ask(t, s, "alice", "router1")
	errs := make([]error, 10)
	var wg sync.WaitGroup
	for i := range errs {
		wg.Go(func() {
			if i%2 == 0 {
				errs[i] = s.Approve(ctx, id, "paul")
			} else {
				errs[i] = s.Deny(ctx, id, "petra", "")
			}
		})
	}
	wg.Wait()
	ok := 0
	for _, err := range errs {
		if err == nil {
			ok++
		} else {
			want(t, err, store.ErrNotPending)
		}
	}
	if ok != 1 {
		t.Errorf("%d decisions were accepted", ok)
	}
	if hasAccess(t, s, "alice", "router1") != (latest(t, s, "alice").Status == "active") {
		t.Error("the access and the decision do not match")
	}
}

func TestSessionsAreKept(t *testing.T) {
	t.Parallel()
	s, url := storetest.New(t)
	storetest.Grant(t, s, "alice", "router1", 30)
	g, _ := s.ActiveGrant(ctx, "alice", "router1")
	now := time.Now()
	for _, rec := range []string{"a", "b"} {
		want(t, s.StartSession(ctx, store.Session{Recording: rec, GrantID: g.ID, User: "alice", Device: "router1", Started: now, AccessEnds: g.Ends}), nil)
	}
	want(t, s.EndSession(ctx, "a", now.Add(time.Minute), "operator_ended", "olivia"), nil)
	if p, err := s.PastSessions(ctx, store.Filter{}, 200); err != nil || len(p) != 1 {
		t.Fatalf("%d sessions, %v", len(p), err)
	}
	for f, n := range map[store.Filter]int{{User: "alice"}: 1, {Device: "router1"}: 1, {User: "bob"}: 0, {User: "alice", Device: "router2"}: 0} {
		p, err := s.PastSessions(ctx, f, 200)
		gs, err2 := s.ActiveGrants(ctx, f)
		if err != nil || err2 != nil || len(p) != n || len(gs) != n {
			t.Errorf("%+v: %d sessions and %d grants, want %d (%v, %v)", f, len(p), len(gs), n, err, err2)
		}
	}
	// After a restart, the session without an end is explained.
	again, err := store.Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer again.Close()
	want(t, again.CloseLeftovers(ctx, "gateway_cut_off"), nil)
	p, err := again.PastSessions(ctx, store.Filter{}, 200)
	if err != nil || len(p) != 2 {
		t.Fatalf("%d sessions, %v", len(p), err)
	}
	if p[0].Recording != "a" || p[0].EndedBy != "olivia" || p[1].Reason != "gateway_cut_off" || p[1].Ended != nil {
		t.Errorf("got %+v", p)
	}
}

func TestGivenAccess(t *testing.T) {
	t.Parallel()
	s, _ := storetest.New(t)
	storetest.Grant(t, s, "alice", "router1", 30)
	want(t, s.RemoveAccess(ctx, "alice", "router1", "olivia"), nil)
	storetest.Grant(t, s, "alice", "router2", 60)
	storetest.Grant(t, s, "alice", "router1", 15)
	want(t, s.Deny(ctx, ask(t, s, "bob", "router1"), "paul", ""), nil) // not given, so not listed
	got, err := s.GivenAccess(ctx, store.Filter{}, 200)
	if err != nil || len(got) != 3 {
		t.Fatalf("%d entries, %v", len(got), err)
	}
	for i, w := range []struct {
		device, status string
		minutes, times int
	}{{"router1", "active", 15, 2}, {"router2", "active", 60, 1}, {"router1", "removed", 30, 2}} {
		g := got[i]
		if g.Requester != "alice" || g.DecidedBy != "paul" || g.Device != w.device || g.Status != w.status || g.Minutes != w.minutes || g.Times != w.times || time.Since(g.At) > time.Minute {
			t.Errorf("entry %d: %+v, want %+v", i, g, w)
		}
	}
	for f, n := range map[store.Filter]int{{Device: "router1"}: 2, {Device: "router2"}: 1, {User: "alice"}: 3, {User: "bob"}: 0} {
		if got, err := s.GivenAccess(ctx, f, 200); err != nil || len(got) != n {
			t.Errorf("%+v: %d entries, %v; want %d", f, len(got), err, n)
		}
	}
	if got, _ := s.GivenAccess(ctx, store.Filter{Device: "router1"}, 1); len(got) != 1 || got[0].Minutes != 15 {
		t.Errorf("the latest is %+v", got)
	}
}
