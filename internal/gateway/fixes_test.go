package gateway

import (
	"context"
	"errors"
	"io"
	"net"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"device-access-manager/internal/store"
	"device-access-manager/internal/storetest"
)

// Without a terminal, the device does not repeat commands, so they would be
// missing from the recording.
func TestCommandsCannotBeHiddenFromTheRecording(t *testing.T) {
	t.Parallel()
	e := start(t, time.Minute, nil)
	c, err := e.dial("alice@router1", e.alice)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	s, err := c.NewSession()
	if err != nil {
		t.Fatal(err)
	}
	out, _ := s.StdoutPipe()
	if err := s.Shell(); err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(out)
	if !strings.Contains(string(b), "needs a terminal") || e.device.Logins() != 0 {
		t.Errorf("%d logins, output: %q", e.device.Logins(), b)
	}

	reqs := make(chan *ssh.Request, 2)
	noEcho := string([]byte{ssh.ECHO, 0, 0, 0, 0, 0})
	reqs <- &ssh.Request{Type: "pty-req", Payload: ssh.Marshal(struct {
		Term       string
		C, R, W, H uint32
		Modes      string
	}{"", 80, 24, 0, 0, noEcho})}
	reqs <- &ssh.Request{Type: "shell"}
	if tty, ok := waitForShell(reqs); !ok || !tty.asked || tty.modes[ssh.ECHO] != 1 {
		t.Errorf("got %+v", tty)
	}
}

func TestReplacedKeyEndsTheSession(t *testing.T) {
	t.Parallel()
	e := start(t, time.Minute, nil)
	sh := e.shell(t)
	eventually(t, "live session", func() bool { return len(e.live()) == 1 })
	k, _ := newKey(t)
	storetest.Exec(t, e.dbURL, `UPDATE users SET authorized_key = '`+pub(k)+`' WHERE name = 'alice'`)
	if err := sh.wait(t, 5*time.Second); err == nil || !strings.Contains(sh.out.String(), "your SSH key was replaced") {
		t.Errorf("%v, output: %q", err, sh.out)
	}
}

// failingOnce refuses the first connection, as when too many files are open.
type failingOnce struct {
	net.Listener
	failed atomic.Bool
}

func (l *failingOnce) Accept() (net.Conn, error) {
	if !l.failed.Swap(true) {
		return nil, errors.New("too many open files")
	}
	return l.Listener.Accept()
}

func TestOneFailedConnectionDoesNotStopTheGateway(t *testing.T) {
	t.Parallel()
	e := start(t, time.Minute, nil)
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	served := make(chan error, 1)
	go func() { served <- e.g.Serve(ctx, &failingOnce{Listener: l}) }()
	e.addr = l.Addr().String()
	sh := e.shell(t)
	eventually(t, "device prompt", func() bool { return strings.Contains(sh.out.String(), "router1>") })
	cancel()
	if err := <-served; err != nil {
		t.Error(err)
	}
}

func TestSecondGatewayLeavesTheFirstAlone(t *testing.T) {
	t.Parallel()
	e := start(t, time.Minute, nil)
	e.shell(t)
	eventually(t, "live session", func() bool { return len(e.live()) == 1 })
	other, err := store.Open(context.Background(), e.dbURL)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	if _, err := New(e.g.cfg, other, e.g.log); !errors.Is(err, store.ErrOtherGateway) {
		t.Errorf("got %v", err)
	}
	if h := e.history(t); len(h) != 0 {
		t.Errorf("an open session is in the history: %+v", h)
	}
}

func TestEndIsWrittenOnceTheDatabaseAnswersAgain(t *testing.T) {
	t.Parallel()
	e := start(t, time.Minute, nil)
	sh := e.shell(t)
	eventually(t, "live session", func() bool { return len(e.live()) == 1 })
	storetest.Exec(t, e.dbURL, `ALTER TABLE sessions RENAME TO gone`)
	sh.client.Close()
	eventually(t, "the failure", func() bool { return strings.Contains(e.logs.String(), "trying again") })
	storetest.Exec(t, e.dbURL, `ALTER TABLE gone RENAME TO sessions`)
	eventually(t, "history", func() bool {
		h := e.history(t)
		return len(h) == 1 && h[0].Reason == reasonLeft && h[0].Ended != nil
	})
}

func TestSessionNumbersDoNotStartAgain(t *testing.T) {
	var a, b liveSessions
	a.add(store.Session{}, "", store.SignIn{})
	b.add(store.Session{}, "", store.SignIn{})
	if x, y := a.all()[0].ID, b.all()[0].ID; x == y || x >= 1<<53 || y >= 1<<53 {
		t.Errorf("numbers %d and %d", x, y)
	}
}
