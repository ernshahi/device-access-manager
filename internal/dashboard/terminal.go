package dashboard

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"time"

	"github.com/coder/websocket"

	"device-access-manager/internal/gateway"
	"device-access-manager/internal/store"
)

const (
	maxTyped    = 64 << 10         // bytes in one message from the browser
	sizeTimeout = 10 * time.Second // for the browser to say how large the terminal is
	sendTimeout = 10 * time.Second // for the browser to take some output
	askEvery    = 20 * time.Second // whether the browser is still there
)

// terminal opens a session on a device in the browser, over a WebSocket. The
// browser sends what is typed as binary messages, and the size of the terminal
// as text, first of all and whenever it changes. The gateway checks the access.
func (s *Server) terminal(r *http.Request, user string) (any, error) {
	c, err := r.Cookie(cookieName)
	if err != nil {
		return nil, err
	}
	signIn, device := store.SignInOf(c.Value), r.PathValue("device")
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Accept refuses other websites, by comparing Origin with Host.
		ws, err := websocket.Accept(w, r, nil)
		if err != nil {
			s.log.Warn("web terminal refused", "user", user, "error", err.Error())
			return
		}
		defer ws.CloseNow()
		ws.SetReadLimit(maxTyped)

		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		size, err := firstSize(ctx, ws)
		if err != nil {
			return
		}
		b := newBrowser(ctx, ws)
		s.gw.Connect(user, device, r.RemoteAddr, signIn, size, gateway.Screen{ReadWriter: b, Resized: b.resized, Left: b.left})
		b.typed.Close() // so that what is typed now holds nothing up
		ws.Close(websocket.StatusNormalClosure, "")
	}), nil
}

func firstSize(ctx context.Context, ws *websocket.Conn) (gateway.Size, error) {
	ctx, cancel := context.WithTimeout(ctx, sizeTimeout)
	defer cancel()
	var size gateway.Size
	_, b, err := ws.Read(ctx)
	if err != nil {
		return size, err
	}
	return size, json.Unmarshal(b, &size)
}

// browser is the person's side of a session.
type browser struct {
	ctx     context.Context
	ws      *websocket.Conn
	typed   *io.PipeReader
	resized chan gateway.Size
	left    chan struct{}
}

func newBrowser(ctx context.Context, ws *websocket.Conn) *browser {
	typed, to := io.Pipe()
	b := &browser{ctx: ctx, ws: ws, typed: typed, resized: make(chan gateway.Size, 1), left: make(chan struct{})}
	go func() {
		defer to.Close()
		defer close(b.left)
		b.listen(to)
	}()
	go b.keepAsking()
	return b
}

// listen passes on what the browser sends, until it is gone.
func (b *browser) listen(typed io.Writer) {
	for {
		kind, data, err := b.ws.Read(b.ctx)
		if err != nil {
			return
		}
		if kind == websocket.MessageBinary {
			// An error means that the session is over. Go on reading, so that
			// the connection can be closed properly.
			typed.Write(data)
			continue
		}
		var size gateway.Size
		if json.Unmarshal(data, &size) != nil {
			b.ws.Close(websocket.StatusUnsupportedData, "")
			return
		}
		select { // only the latest size counts
		case <-b.resized:
		default:
		}
		b.resized <- size
	}
}

// keepAsking notices a browser that is gone without a word, such as when a
// laptop is closed.
func (b *browser) keepAsking() {
	tick := time.NewTicker(askEvery)
	defer tick.Stop()
	for {
		select {
		case <-b.ctx.Done():
			return
		case <-tick.C:
		}
		ctx, cancel := context.WithTimeout(b.ctx, askEvery)
		err := b.ws.Ping(ctx)
		cancel()
		if err != nil {
			b.ws.CloseNow()
			return
		}
	}
}

func (b *browser) Read(p []byte) (int, error) { return b.typed.Read(p) }

func (b *browser) Write(p []byte) (int, error) {
	ctx, cancel := context.WithTimeout(b.ctx, sendTimeout)
	defer cancel()
	if err := b.ws.Write(ctx, websocket.MessageBinary, p); err != nil {
		return 0, err
	}
	return len(p), nil
}
