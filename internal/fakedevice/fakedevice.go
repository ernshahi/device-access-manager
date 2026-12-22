// Package fakedevice is a small SSH server that imitates a Cisco-style router.
// It exists for tests and demos only.
package fakedevice

import (
	"crypto/subtle"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"strings"
	"sync/atomic"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/term"
)

// Device is one imitation router.
type Device struct {
	Name     string
	Username string
	Password string
	HostKey  ssh.Signer

	logins atomic.Int64
	active atomic.Int64
}

// Logins is how many successful logins there have been.
func (d *Device) Logins() int { return int(d.logins.Load()) }

// Active is how many logged-in connections are open now.
func (d *Device) Active() int { return int(d.active.Load()) }

// Serve handles connections until the listener is closed.
func (d *Device) Serve(l net.Listener) error {
	cfg := &ssh.ServerConfig{
		PasswordCallback: func(c ssh.ConnMetadata, password []byte) (*ssh.Permissions, error) {
			if c.User() == d.Username && subtle.ConstantTimeCompare(password, []byte(d.Password)) == 1 {
				return nil, nil
			}
			return nil, errors.New("login invalid")
		},
	}
	cfg.AddHostKey(d.HostKey)
	for {
		nc, err := l.Accept()
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return nil
			}
			return err
		}
		go d.handle(nc, cfg)
	}
}

func (d *Device) handle(nc net.Conn, cfg *ssh.ServerConfig) {
	defer nc.Close()
	conn, chans, reqs, err := ssh.NewServerConn(nc, cfg)
	if err != nil {
		return
	}
	d.logins.Add(1)
	d.active.Add(1)
	defer d.active.Add(-1)
	go ssh.DiscardRequests(reqs)
	for nch := range chans {
		if nch.ChannelType() != "session" {
			nch.Reject(ssh.UnknownChannelType, "only sessions are supported")
			continue
		}
		ch, chReqs, err := nch.Accept()
		if err != nil {
			return
		}
		go d.session(conn, ch, chReqs)
	}
}

func (d *Device) session(conn ssh.Conn, ch ssh.Channel, reqs <-chan *ssh.Request) {
	t := term.NewTerminal(ch, d.Name+">")
	for r := range reqs {
		switch r.Type {
		case "pty-req":
			r.Reply(true, nil)
		case "window-change":
			if len(r.Payload) >= 8 {
				t.SetSize(int(binary.BigEndian.Uint32(r.Payload)), int(binary.BigEndian.Uint32(r.Payload[4:])))
			}
		case "shell":
			r.Reply(true, nil)
			go d.shell(conn, ch, t)
		default:
			r.Reply(false, nil)
		}
	}
}

func (d *Device) shell(conn ssh.Conn, ch ssh.Channel, t *term.Terminal) {
	defer conn.Close()
	fmt.Fprintf(t, "\n%s (imitation device for testing)\n\n", d.Name)
	for {
		line, err := t.ReadLine()
		if err != nil {
			return
		}
		out, exit := d.run(line)
		if exit {
			ch.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{0}))
			ch.Close()
			return
		}
		fmt.Fprint(t, out)
	}
}

func (d *Device) run(line string) (out string, exit bool) {
	f := strings.Fields(line)
	switch {
	case len(f) == 0:
		return "", false
	case matches(f, "exit"), matches(f, "logout"):
		return "", true
	case f[0] == "?", matches(f, "help"):
		return "  show version\n  show clock\n  show ip interface brief\n  exit\n", false
	case matches(f, "show", "version"):
		return "Imitation IOS Software, Version 0.1\n" + d.Name + " uptime is 3 weeks, 2 days\n", false
	case matches(f, "show", "clock"):
		return time.Now().UTC().Format("15:04:05.000 UTC Mon Jan 2 2006") + "\n", false
	case matches(f, "show", "ip", "interface", "brief"):
		return "Interface              IP-Address      Status   Protocol\n" +
			"GigabitEthernet0/0     192.0.2.1       up       up\n" +
			"GigabitEthernet0/1     unassigned      down     down\n", false
	}
	return "% Invalid input detected\n", false
}

// matches accepts shortened words, as Cisco devices do ("sh ver").
func matches(got []string, want ...string) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		if len(got[i]) < 2 || !strings.HasPrefix(want[i], strings.ToLower(got[i])) {
			return false
		}
	}
	return true
}
