// Package gateway is the SSH proxy between engineers and network devices. It
// checks that access is allowed, logs in to the device itself, records the
// session and ends it when access runs out.
package gateway

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/crypto/ssh"

	"device-access-manager/internal/recording"
	"device-access-manager/internal/store"
)

const (
	loginTimeout  = 15 * time.Second // for an engineer to sign in
	startTimeout  = 30 * time.Second // from signing in to opening a session
	deviceTimeout = 10 * time.Second // to reach and log in to a device
	maxConns      = 256

	databaseTimeout = 5 * time.Second
	acceptPause     = 200 * time.Millisecond // after a connection could not be accepted
	retryPause      = 2 * time.Second        // before writing to the database again
)

// Gateway serves engineers' SSH connections.
type Gateway struct {
	cfg *Config
	log *slog.Logger
	ssh *ssh.ServerConfig
	dir *Directory

	store *store.Store
	live  liveSessions
	ended atomic.Uint64  // how many sessions have ended
	late  sync.WaitGroup // endings that could not be written down yet
	slots chan struct{}  // has room for the connections at the same time
	web   webSessions
}

// New prepares a gateway from a loaded configuration. If the database has no
// people or devices yet, it takes them from the configuration.
func New(cfg *Config, db *store.Store, log *slog.Logger) (*Gateway, error) {
	if err := os.MkdirAll(cfg.RecordingsDir, 0o700); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), databaseTimeout)
	defer cancel()
	if err := db.OnlyGateway(ctx); err != nil {
		return nil, err
	}
	if err := db.CloseLeftovers(ctx, reasonUnknown); err != nil {
		return nil, err
	}
	g := &Gateway{cfg: cfg, log: log, store: db, dir: NewDirectory(store.Directory{}), slots: make(chan struct{}, maxConns)}
	if err := g.loadDirectory(ctx); err != nil {
		return nil, err
	}
	g.ssh = &ssh.ServerConfig{PublicKeyCallback: g.checkKey}
	g.ssh.AddHostKey(cfg.hostKey)
	return g, nil
}

func (g *Gateway) loadDirectory(ctx context.Context) error {
	if err := g.dir.Refresh(ctx, g.store); err != nil {
		return fmt.Errorf("read people and devices: %w", err)
	}
	if now := g.dir.now.Load(); len(g.cfg.Users) > 0 && len(now.Users) == 0 && len(now.Devices) == 0 {
		d, err := g.cfg.directory(g.dir)
		if err != nil {
			return err
		}
		saved, err := g.store.FirstDirectory(ctx, d)
		if err != nil {
			return fmt.Errorf("copy people and devices into the database: %w", err)
		}
		if saved {
			g.log.Info("people, teams and devices were copied into the database")
		}
		if err := g.dir.Refresh(ctx, g.store); err != nil {
			return fmt.Errorf("read people and devices: %w", err)
		}
	} else if len(g.cfg.Users) > 0 {
		g.log.Info("people, teams and devices come from the database; those in the configuration file are only used with -import")
	}
	devices, bad := g.dir.Devices(), 0
	for i := range devices {
		if _, err := unseal(g.cfg.key, &devices[i]); err != nil {
			bad++
		}
	}
	if bad > 0 {
		g.log.Error("some device passwords cannot be decrypted; is encryption_key the right one?", "devices", bad)
	}
	return nil
}

// Directory returns the people, teams and devices the gateway works with.
func (g *Gateway) Directory() *Directory { return g.dir }

// Serve handles connections until ctx is cancelled, then closes every session
// and waits for the recordings to be finished.
func (g *Gateway) Serve(ctx context.Context, l net.Listener) error {
	ctx, cancel := context.WithCancel(ctx)
	var wg sync.WaitGroup
	defer g.late.Wait()
	defer g.web.stop()
	defer wg.Wait()
	defer cancel()
	g.web.start(ctx)
	context.AfterFunc(ctx, func() { l.Close() })

	wg.Go(func() { g.watchChanges(ctx) })

	for {
		nc, err := l.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			if errors.Is(err, net.ErrClosed) {
				return err
			}
			// Such as too many open files. That passes, and the sessions that
			// are open must not end because of it.
			g.log.Error("a connection could not be accepted", "error", err.Error())
			select {
			case <-ctx.Done():
			case <-time.After(acceptPause):
			}
			continue
		}
		select {
		case g.slots <- struct{}{}:
		default:
			g.log.Warn("connection refused: too many connections")
			nc.Close()
			continue
		}
		wg.Go(func() {
			defer func() { <-g.slots }()
			stop := context.AfterFunc(ctx, func() { nc.Close() })
			defer stop()
			defer nc.Close()
			g.handle(ctx, nc)
		})
	}
}

// splitLogin separates "alice@router1" into the person and the device.
func splitLogin(login string) (user, device string) {
	i := strings.LastIndexByte(login, '@')
	if i < 0 {
		return login, ""
	}
	return login[:i], login[i+1:]
}

// keyExtension is where the connection keeps the key it was made with.
const keyExtension = "key"

func (g *Gateway) checkKey(c ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
	name, _ := splitLogin(c.User())
	if k := string(key.Marshal()); g.dir.hasKey(name, k) {
		return &ssh.Permissions{Extensions: map[string]string{keyExtension: k}}, nil
	}
	return nil, errors.New("unknown user or key")
}

func (g *Gateway) handle(ctx context.Context, nc net.Conn) {
	nc.SetDeadline(time.Now().Add(loginTimeout))
	conn, chans, reqs, err := ssh.NewServerConn(nc, g.ssh)
	if err != nil {
		g.log.Info("sign-in failed", "from", nc.RemoteAddr().String(), "error", err.Error())
		return
	}
	nc.SetDeadline(time.Time{})
	go ssh.DiscardRequests(reqs)

	idle := time.AfterFunc(startTimeout, func() { conn.Close() })
	defer idle.Stop()

	var wg sync.WaitGroup
	defer wg.Wait()
	used := false
	for nch := range chans {
		// Anything but one session, such as port forwarding, would be a way
		// around the recording.
		if nch.ChannelType() != "session" || used {
			nch.Reject(ssh.Prohibited, "only one terminal session is allowed")
			continue
		}
		ch, chReqs, err := nch.Accept()
		if err != nil {
			return
		}
		used = true
		wg.Go(func() {
			defer conn.Close()
			g.session(ctx, conn, ch, chReqs, idle)
		})
	}
}

type terminal struct {
	asked         bool // whether the engineer's side asked for one
	name          string
	width, height int
	modes         ssh.TerminalModes
}

// engineer is a person who wants a session, over SSH or in the web app.
type engineer struct {
	user, device, from string

	// How they signed in: with an SSH key, unless there is a web sign-in.
	key    string
	signIn store.SignIn

	tty terminal
	io.ReadWriter
	resized <-chan Size
	left    <-chan struct{}     // closed when they are gone
	exit    func(status uint32) // the last thing they are told
}

// Size is the size of a terminal in characters.
type Size struct{ Cols, Rows uint32 }

// keyReplaced reports whether they signed in with a key that is not theirs any more.
func (g *Gateway) keyReplaced(user, key string, signIn store.SignIn) bool {
	return signIn == store.SignIn{} && !g.dir.hasKey(user, key)
}

func (g *Gateway) session(ctx context.Context, conn *ssh.ServerConn, ch ssh.Channel, reqs <-chan *ssh.Request, idle *time.Timer) {
	tty, ok := waitForShell(reqs)
	if !ok {
		return
	}
	idle.Stop()

	user, device := splitLogin(conn.User())
	left, resized := make(chan struct{}), make(chan Size)
	go func() { conn.Wait(); close(left) }()
	go func() {
		for r := range reqs {
			if r.Type == "window-change" {
				if w, h, ok := parseResize(r.Payload); ok {
					select {
					case resized <- Size{w, h}:
					case <-left:
					}
				}
			}
			r.Reply(false, nil)
		}
	}()
	g.connect(ctx, engineer{
		user: user, device: device, from: conn.RemoteAddr().String(), key: conn.Permissions.Extensions[keyExtension],
		tty: tty, ReadWriter: ch, resized: resized, left: left, exit: func(status uint32) { sendExit(ch, status) },
	})
}

// connect checks that the engineer may use the device, and connects and records
// them until the session ends. Every session goes through here.
func (g *Gateway) connect(ctx context.Context, e engineer) {
	user, deviceName, tty := e.user, e.device, e.tty
	log := g.log.With("user", user, "device", deviceName, "from", e.from)
	fail := func(msg string) {
		fmt.Fprintf(e, "%s\r\n", msg)
		e.exit(1)
	}

	// Commands are only recorded because the device repeats them on a terminal.
	if !tty.asked {
		log.Warn("refused: no terminal")
		fail("A session needs a terminal, so that it can be recorded. Connect without -T, or add -tt.")
		return
	}

	ask, cancel := context.WithTimeout(ctx, databaseTimeout)
	defer cancel()
	grant, err := g.store.ActiveGrant(ask, user, deviceName)
	if err != nil {
		log.Error("access could not be checked", "error", err.Error())
		fail("Your access could not be checked. Try again in a moment.")
		return
	}
	dev := g.dir.Device(deviceName)
	if grant == nil || dev == nil || !g.dir.HasRole(user, RoleEngineer) || g.keyReplaced(user, e.key, e.signIn) {
		// The same answer for all, so device names cannot be guessed.
		log.Warn("access denied")
		fail("You have no active access to this device. Ask for it in the web app.")
		return
	}

	// Recording starts before the device is contacted: no recording, no access.
	path, rec, err := g.newRecording(user, deviceName, tty)
	if err != nil {
		log.Error("recording could not start", "error", err.Error())
		fail("The session cannot be recorded, so it was not started.")
		return
	}
	log = log.With("recording", filepath.Base(path))
	defer func() {
		if err := rec.Close(); err != nil {
			log.Error("recording could not be finished", "error", err.Error())
		}
	}()

	client, err := g.dial(dev)
	if err != nil {
		log.Error("device login failed", "error", err.Error())
		fail("The gateway could not log in to the device.")
		return
	}
	defer client.Close()

	log.Info("session started", "access_ends", grant.Ends.UTC().Format(time.RFC3339))
	s := store.Session{
		GrantID: grant.ID, User: user, Device: dev.Name, Vendor: dev.Vendor, Site: dev.Site,
		From: e.from, Started: time.Now(), AccessEnds: grant.Ends,
		Recording: filepath.Base(path),
	}
	if err := g.startSession(s); err != nil {
		log.Error("history could not be written", "error", err.Error())
		fail("The session cannot be recorded, so it was not started.")
		return
	}
	ended, remove := g.live.add(s, e.key, e.signIn)
	why := relay(ctx, e, client, rec, grant.Ends, ended)
	client.Close()
	// Into the history first, so the session is never missing from both lists.
	now := time.Now()
	if err := g.endSession(s, now, why); err != nil {
		log.Error("history could not be written; trying again", "error", err.Error())
		g.late.Go(func() { g.keepEnding(ctx, log, s, now, why) })
	}
	remove()
	if why.by != "" {
		log = log.With("ended_by", why.by)
	}
	log.Info("session ended", "reason", why.reason)

	if msg := farewell[why.reason]; msg != "" {
		// The engineer's side may have stopped reading, so do not wait for long.
		sent := make(chan struct{})
		go func() {
			defer close(sent)
			fmt.Fprintf(e, "\r\nSession closed: %s.\r\n", msg)
			e.exit(1)
		}()
		select {
		case <-sent:
		case <-time.After(time.Second):
		}
		return
	}
	e.exit(why.status)
}

// These use their own time limit, because a session must also be written down
// while the gateway is stopping.
func (g *Gateway) startSession(s store.Session) error {
	ctx, cancel := context.WithTimeout(context.Background(), databaseTimeout)
	defer cancel()
	return g.store.StartSession(ctx, s)
}

func (g *Gateway) endSession(s store.Session, at time.Time, why ending) error {
	ctx, cancel := context.WithTimeout(context.Background(), databaseTimeout)
	defer cancel()
	err := g.store.EndSession(ctx, s.Recording, at, why.reason, why.by)
	if err == nil {
		g.ended.Add(1)
	}
	return err
}

// keepEnding writes down the end of a session once the database answers again.
// When the gateway stops, it tries a last time.
func (g *Gateway) keepEnding(ctx context.Context, log *slog.Logger, s store.Session, at time.Time, why ending) {
	for last := false; !last; {
		select {
		case <-ctx.Done():
			last = true
		case <-time.After(retryPause):
		}
		err := g.endSession(s, at, why)
		if err == nil {
			log.Info("history was written after all")
			return
		}
		if last || errors.Is(err, store.ErrNoSession) {
			log.Error("the end of the session is missing from the history", "reason", why.reason, "error", err.Error())
			return
		}
	}
}

// waitForShell answers the requests that come before the terminal starts.
func waitForShell(reqs <-chan *ssh.Request) (terminal, bool) {
	tty := terminal{width: 80, height: 24}
	for r := range reqs {
		switch r.Type {
		case "pty-req":
			var p struct {
				Term                 string
				Cols, Rows, PxW, PxH uint32
				Modes                string
			}
			if ssh.Unmarshal(r.Payload, &p) != nil {
				r.Reply(false, nil)
				continue
			}
			tty.asked, tty.name, tty.modes = true, p.Term, parseModes([]byte(p.Modes))
			tty.modes[ssh.ECHO] = 1 // or commands would be missing from the recording
			tty.setSize(p.Cols, p.Rows)
			r.Reply(true, nil)
		case "window-change":
			if w, h, ok := parseResize(r.Payload); ok {
				tty.setSize(w, h)
			}
		case "shell":
			r.Reply(true, nil)
			return tty, true
		default: // exec, subsystem (sftp), env, agent forwarding
			r.Reply(false, nil)
		}
	}
	return tty, false
}

func (t *terminal) setSize(w, h uint32) {
	if w > 0 && h > 0 && w <= 10000 && h <= 10000 {
		t.width, t.height = int(w), int(h)
	}
}

func parseResize(p []byte) (w, h uint32, ok bool) {
	var s struct{ Cols, Rows, PxW, PxH uint32 }
	err := ssh.Unmarshal(p, &s)
	return s.Cols, s.Rows, err == nil
}

// parseModes decodes terminal modes (RFC 4254, section 8).
func parseModes(p []byte) ssh.TerminalModes {
	modes := ssh.TerminalModes{}
	for len(p) >= 5 && p[0] != 0 && p[0] < 160 {
		modes[p[0]] = uint32(p[1])<<24 | uint32(p[2])<<16 | uint32(p[3])<<8 | uint32(p[4])
		p = p[5:]
	}
	return modes
}

func (g *Gateway) newRecording(user, device string, tty terminal) (string, *recording.Recorder, error) {
	id := make([]byte, 4)
	rand.Read(id)
	name := fmt.Sprintf("%s_%s_%s_%s.cast", time.Now().UTC().Format("20060102T150405Z"), user, device, hex.EncodeToString(id))
	path := filepath.Join(g.cfg.RecordingsDir, name)
	rec, err := recording.Create(path, user+" on "+device, tty.width, tty.height)
	return path, rec, err
}

// dial logs in to the device, accepting only its known host key.
func (g *Gateway) dial(d *Device) (*ssh.Client, error) {
	password, err := unseal(g.cfg.key, d)
	if err != nil {
		return nil, err
	}
	hostKey, err := parseKey(d.HostKey)
	if err != nil {
		return nil, fmt.Errorf("host_key: %w", err)
	}
	nc, err := net.DialTimeout("tcp", d.Address, deviceTimeout)
	if err != nil {
		return nil, err
	}
	nc.SetDeadline(time.Now().Add(deviceTimeout))
	conn, chans, reqs, err := ssh.NewClientConn(nc, d.Address, &ssh.ClientConfig{
		User:            d.Username,
		HostKeyCallback: ssh.FixedHostKey(hostKey),
		// A key of another type would fail the check above, so ask for this one.
		HostKeyAlgorithms: hostKeyAlgorithms(hostKey),
		Auth: []ssh.AuthMethod{
			ssh.Password(password),
			// Many network devices ask for the password this way instead.
			ssh.KeyboardInteractive(func(_, _ string, questions []string, echos []bool) ([]string, error) {
				if len(questions) == 0 {
					return nil, nil
				}
				if len(questions) != 1 || echos[0] {
					return nil, errors.New("the device asked for something other than a password")
				}
				return []string{password}, nil
			}),
		},
	})
	if err != nil {
		nc.Close()
		return nil, err
	}
	nc.SetDeadline(time.Time{})
	return ssh.NewClient(conn, chans, reqs), nil
}

func hostKeyAlgorithms(k ssh.PublicKey) []string {
	if k.Type() == ssh.KeyAlgoRSA {
		return []string{ssh.KeyAlgoRSASHA512, ssh.KeyAlgoRSASHA256}
	}
	return []string{k.Type()}
}

// Why a session ended, as written to the log and the history.
const (
	reasonDone      = "finished"
	reasonLeft      = "engineer_disconnected"
	reasonExpired   = "access_expired"
	reasonRecording = "recording_failed"
	reasonDevice    = "device_refused"
	reasonOperator  = "operator_ended"
	reasonRemoved   = "access_removed"
	reasonKey       = "key_replaced"
	reasonSignedOut = "signed_out"
	reasonStopped   = "gateway_stopped"
	reasonUnknown   = "gateway_cut_off" // found when the gateway starts again
)

// farewell is what the engineer is told when the gateway closes the session.
var farewell = map[string]string{
	reasonExpired:   "your access has expired",
	reasonRecording: "recording failed",
	reasonOperator:  "an operator ended it",
	reasonRemoved:   "your access was removed",
	reasonKey:       "your SSH key was replaced",
	reasonSignedOut: "you are not signed in to the web app any more",
	reasonStopped:   "the gateway was stopped",
}

// ending says why a session ended.
type ending struct {
	reason string
	status uint32 // exit status for the engineer's SSH client
	by     string // who ended it, if someone did
}

// relay connects the engineer to the device until one of them leaves, access
// ends, recording fails, someone ends it or the gateway stops.
func relay(ctx context.Context, e engineer, client *ssh.Client, rec *recording.Recorder, end time.Time, ended <-chan ending) ending {
	tty := e.tty
	s, err := client.NewSession()
	if err != nil {
		return ending{reason: reasonDevice, status: 1}
	}
	defer s.Close()
	recFailed := make(chan struct{}, 1)
	out := &recordedOutput{rec: rec, to: e, failed: recFailed}
	s.Stdout, s.Stderr = out, out
	stdin, err := s.StdinPipe()
	if err != nil {
		return ending{reason: reasonDevice, status: 1}
	}
	if err := s.RequestPty(tty.name, tty.height, tty.width, tty.modes); err != nil {
		return ending{reason: reasonDevice, status: 1}
	}
	if err := s.Shell(); err != nil {
		return ending{reason: reasonDevice, status: 1}
	}

	go func() {
		io.Copy(stdin, e)
		stdin.Close()
	}()
	over := make(chan struct{})
	defer close(over)
	go func() {
		for {
			select {
			case to := <-e.resized:
				tty.setSize(to.Cols, to.Rows)
				s.WindowChange(tty.height, tty.width)
				if rec.Resize(tty.width, tty.height) != nil {
					out.fail()
				}
			case <-over:
				return
			}
		}
	}()
	done := make(chan error, 1)
	go func() { done <- s.Wait() }()

	gone := func() ending {
		if ctx.Err() != nil { // Serve closed the connection
			return ending{reason: reasonStopped, status: 1}
		}
		return ending{reason: reasonLeft, status: 1}
	}
	for {
		// Look at the clock at least every second. One long timer would run
		// late if the computer went to sleep.
		remaining := time.Until(end)
		if remaining <= 0 {
			return ending{reason: reasonExpired, status: 1}
		}
		select {
		case err := <-done:
			// When the engineer's side goes away, the device often closes too,
			// and either can be noticed first. Look for the real cause.
			select {
			case <-e.left:
				return gone()
			case <-time.After(50 * time.Millisecond):
			}
			var exit *ssh.ExitError
			if errors.As(err, &exit) {
				return ending{reason: reasonDone, status: uint32(exit.ExitStatus())}
			}
			if err != nil {
				return ending{reason: reasonDone, status: 1}
			}
			return ending{reason: reasonDone, status: 0}
		case <-e.left:
			return gone()
		case <-ctx.Done():
			return ending{reason: reasonStopped, status: 1}
		case why := <-ended:
			return why
		case <-recFailed:
			return ending{reason: reasonRecording, status: 1}
		case <-time.After(min(remaining, time.Second)):
		}
	}
}

// recordedOutput records device output before the engineer sees it.
type recordedOutput struct {
	rec    *recording.Recorder
	to     io.Writer
	failed chan struct{}
}

func (o *recordedOutput) Write(p []byte) (int, error) {
	if _, err := o.rec.Write(p); err != nil {
		o.fail()
		return 0, err
	}
	return o.to.Write(p)
}

func (o *recordedOutput) fail() {
	select {
	case o.failed <- struct{}{}:
	default:
	}
}

func sendExit(ch ssh.Channel, status uint32) {
	ch.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{status}))
	ch.Close()
}
