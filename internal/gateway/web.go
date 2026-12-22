package gateway

import (
	"context"
	"io"
	"sync"

	"golang.org/x/crypto/ssh"

	"device-access-manager/internal/store"
)

// Screen is a terminal in the web app.
type Screen struct {
	io.ReadWriter
	Resized <-chan Size
	Left    <-chan struct{} // closed when the person is gone
}

// webSessions lets Serve wait for the sessions that it did not accept itself.
// The zero value accepts none.
type webSessions struct {
	mu  sync.Mutex
	ctx context.Context // nil unless the gateway is serving
	wg  sync.WaitGroup
}

func (w *webSessions) start(ctx context.Context) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.ctx = ctx
}

func (w *webSessions) stop() {
	w.start(nil)
	w.wg.Wait()
}

// join returns the context to work under, or nil if the gateway is stopping.
func (w *webSessions) join() context.Context {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.ctx != nil {
		w.wg.Add(1)
	}
	return w.ctx
}

// Connect gives someone who is signed in to the web app a session on a device.
// It returns when the session is over. The rules are the same as over SSH, but
// the session depends on the web sign-in instead of an SSH key.
func (g *Gateway) Connect(user, device, from string, signIn store.SignIn, size Size, s Screen) {
	ctx := g.web.join()
	if ctx == nil {
		io.WriteString(s, "The gateway is stopping. Try again in a moment.\r\n")
		return
	}
	defer g.web.wg.Done()
	select {
	case g.slots <- struct{}{}:
		defer func() { <-g.slots }()
	default:
		g.log.Warn("web session refused: too many connections")
		io.WriteString(s, "Too many people are connected. Try again in a moment.\r\n")
		return
	}
	tty := terminal{asked: true, name: "xterm-256color", width: 80, height: 24, modes: ssh.TerminalModes{ssh.ECHO: 1}}
	tty.setSize(size.Cols, size.Rows)
	g.connect(ctx, engineer{
		user: user, device: device, from: from + " (web app)", signIn: signIn,
		tty: tty, ReadWriter: s, resized: s.Resized, left: s.Left, exit: func(uint32) {},
	})
}
