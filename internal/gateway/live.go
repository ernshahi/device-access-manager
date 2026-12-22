package gateway

import (
	"cmp"
	"context"
	"errors"
	"math/rand/v2"
	"slices"
	"sync"
	"time"

	"device-access-manager/internal/store"
)

// liveSessions is the list of open sessions. The zero value is ready to use.
type liveSessions struct {
	mu   sync.Mutex
	last uint64
	open map[uint64]openSession
}

type openSession struct {
	store.Session
	key    string // the SSH key they signed in with, or their web sign-in
	signIn store.SignIn
	end    chan ending // tells the session to end, and why
}

// stop asks the session to end. The first reason given counts.
func (s openSession) stop(why ending) {
	select {
	case s.end <- why:
	default:
	}
}

// add lists a session. If it must end early, the reason arrives on end.
func (l *liveSessions) add(s store.Session, key string, signIn store.SignIn) (end <-chan ending, remove func()) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.open == nil {
		l.open = map[uint64]openSession{}
		// Not from 1, or a page from before a restart could end another
		// session. JavaScript is exact up to 2^53.
		l.last = rand.Uint64N(1 << 52)
	}
	l.last++
	s.ID = l.last
	o := openSession{s, key, signIn, make(chan ending, 1)}
	l.open[s.ID] = o
	return o.end, func() {
		l.mu.Lock()
		defer l.mu.Unlock()
		delete(l.open, s.ID)
	}
}

func (l *liveSessions) all() []openSession {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := make([]openSession, 0, len(l.open))
	for _, s := range l.open {
		out = append(out, s)
	}
	slices.SortFunc(out, func(a, b openSession) int { return cmp.Compare(a.ID, b.ID) })
	return out
}

// Live returns the sessions open now, oldest first.
func (g *Gateway) Live() []store.Session {
	open := g.live.all()
	out := make([]store.Session, len(open))
	for i, s := range open {
		out[i] = s.Session
	}
	return out
}

// HistoryVersion changes whenever a session ends.
func (g *Gateway) HistoryVersion() uint64 { return g.ended.Load() }

// End disconnects a session on behalf of the operator named by. It reports
// false if the session is no longer open. The engineer may connect again while
// their access lasts.
func (g *Gateway) End(id uint64, by string) bool {
	g.live.mu.Lock()
	s, ok := g.live.open[id]
	g.live.mu.Unlock()
	if ok {
		s.stop(ending{reason: reasonOperator, status: 1, by: by})
	}
	return ok
}

// watchChanges keeps the directory current, and ends sessions whose access was
// taken away. It asks about everything at once, every second. If the database
// does not answer, sessions carry on until their known end time.
func (g *Gateway) watchChanges(ctx context.Context) {
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	failing := false
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		err := g.checkChanges(ctx)
		if err != nil && !failing && ctx.Err() == nil {
			g.log.Error("cannot check for changes", "error", err.Error())
		}
		failing = err != nil
	}
}

func (g *Gateway) checkChanges(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, databaseTimeout)
	defer cancel()
	if err := g.dir.Refresh(ctx, g.store); err != nil {
		return err
	}
	// The other checks matter more, so they are done in any case.
	return errors.Join(g.endWithoutAccess(ctx), g.store.OnlyGateway(ctx))
}

// endWithoutAccess ends the sessions of people who may not go on.
func (g *Gateway) endWithoutAccess(ctx context.Context) error {
	open := g.live.all()
	if len(open) == 0 {
		return nil
	}
	grants := make([]int64, len(open))
	var signIns []store.SignIn
	for i, s := range open {
		grants[i] = s.GrantID
		if s.signIn != (store.SignIn{}) {
			signIns = append(signIns, s.signIn)
		}
	}
	signedIn, err := g.store.SignedIn(ctx, signIns)
	if err != nil {
		return err
	}
	removed, err := g.store.Removed(ctx, grants)
	if err != nil {
		return err
	}
	for _, s := range open {
		by, gone := removed[s.GrantID]
		// The person or the device may also have been turned off.
		if gone || !g.dir.HasRole(s.User, RoleEngineer) || g.dir.Device(s.Device) == nil {
			s.stop(ending{reason: reasonRemoved, status: 1, by: by})
		} else if g.keyReplaced(s.User, s.key, s.signIn) {
			s.stop(ending{reason: reasonKey, status: 1})
		} else if s.signIn != (store.SignIn{}) && signedIn[s.signIn] != s.User {
			s.stop(ending{reason: reasonSignedOut, status: 1})
		}
	}
	return nil
}
