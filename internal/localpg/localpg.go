// Package localpg runs a private PostgreSQL server for the demo and the tests.
// It listens on a socket that only this account can open, and is separate from
// any other PostgreSQL on the computer.
package localpg

import (
	"bytes"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"
)

// Server is a running PostgreSQL.
type Server struct {
	bin, socket string
	cmd         *exec.Cmd
	log         *bytes.Buffer
	exited      chan struct{}
}

// Start runs a server that keeps its data in dir, which is created if needed.
func Start(dir string, options ...string) (*Server, error) {
	bin, err := find()
	if err != nil {
		return nil, err
	}
	if _, err := os.Stat(filepath.Join(dir, "PG_VERSION")); os.IsNotExist(err) {
		out, err := exec.Command(filepath.Join(bin, "initdb"), "-D", dir, "-U", "dam",
			"--auth=trust", "--encoding=UTF8", "--locale=C", "--no-sync").CombinedOutput()
		if err != nil {
			return nil, fmt.Errorf("initdb: %w\n%s", err, out)
		}
	} else if _, err := os.Stat(filepath.Join(dir, "postmaster.pid")); err == nil {
		// Left running if the program was killed.
		exec.Command(filepath.Join(bin, "pg_ctl"), "-D", dir, "-m", "fast", "-w", "stop").Run()
	}
	// Socket paths must be short, so the socket is not in dir. MkdirTemp makes
	// a folder that only this account can open.
	socket, err := os.MkdirTemp("", "dam")
	if err != nil {
		return nil, err
	}
	s := &Server{bin: bin, socket: socket, log: &bytes.Buffer{}, exited: make(chan struct{})}
	args := []string{"-D", dir, "-k", socket, "-c", "listen_addresses="}
	for _, o := range options {
		args = append(args, "-c", o)
	}
	s.cmd = exec.Command(filepath.Join(bin, "postgres"), args...)
	s.cmd.Stdout, s.cmd.Stderr = s.log, s.log
	// In its own group, so Ctrl+C does not stop it before the gateway is done.
	s.cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := s.cmd.Start(); err != nil {
		os.RemoveAll(socket)
		return nil, err
	}
	go func() { s.cmd.Wait(); close(s.exited) }()
	for range 200 {
		if exec.Command(filepath.Join(bin, "pg_isready"), "-q", "-h", socket).Run() == nil {
			return s, nil
		}
		select {
		case <-s.exited:
			os.RemoveAll(socket)
			return nil, fmt.Errorf("PostgreSQL did not start:\n%s", s.log)
		case <-time.After(50 * time.Millisecond):
		}
	}
	s.Stop()
	return nil, fmt.Errorf("PostgreSQL did not start in time:\n%s", s.log)
}

// URL is the address of a database on the server.
func (s *Server) URL(database string) string {
	return "postgres:///" + database + "?user=dam&host=" + url.QueryEscape(s.socket)
}

// Stop shuts the server down and waits for it.
func (s *Server) Stop() {
	s.cmd.Process.Signal(os.Interrupt)
	select {
	case <-s.exited:
	case <-time.After(10 * time.Second):
		s.cmd.Process.Signal(syscall.SIGQUIT)
		<-s.exited
	}
	os.RemoveAll(s.socket)
}

// find returns the folder with the PostgreSQL programs.
func find() (string, error) {
	if p, err := exec.LookPath("initdb"); err == nil {
		return filepath.Dir(p), nil
	}
	for _, pattern := range []string{
		"/Library/PostgreSQL/*/bin",
		"/opt/homebrew/opt/postgresql@*/bin",
		"/usr/local/opt/postgresql@*/bin",
		"/Applications/Postgres.app/Contents/Versions/latest/bin",
		"/usr/lib/postgresql/*/bin",
	} {
		dirs, _ := filepath.Glob(pattern)
		for i := len(dirs) - 1; i >= 0; i-- { // the newest is last
			if _, err := os.Stat(filepath.Join(dirs[i], "initdb")); err == nil {
				return dirs[i], nil
			}
		}
	}
	return "", fmt.Errorf("PostgreSQL was not found; install it, or add its bin folder to PATH")
}
