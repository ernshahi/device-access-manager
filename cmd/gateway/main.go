// Command gateway runs the SSH gateway from a configuration file.
package main

import (
	"cmp"
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"golang.org/x/term"

	"device-access-manager/internal/dashboard"
	"device-access-manager/internal/gateway"
	"device-access-manager/internal/settings"
	"device-access-manager/internal/store"
)

func main() {
	path := flag.String("config", "gateway.json", "configuration file")
	hash := flag.Bool("hash-password", false, "ask for a password, print its password_hash and exit")
	load := flag.Bool("import", false, "make the people, teams and devices in the database match the configuration file, and exit")
	force := flag.Bool("force", false, "with -import: also undo changes made in the web app")
	admin := flag.String("make-admin", "", "give the person with this `name` the administrator role, and exit")
	newKey := flag.String("new-key", "", "write a new encryption key to this `file` and exit")
	flag.Parse()
	if *newKey != "" {
		if err := gateway.NewEncryptionKey(*newKey); err != nil {
			fmt.Fprintln(os.Stderr, "gateway:", err)
			os.Exit(1)
		}
		fmt.Println("Keep a copy of this key somewhere safe, away from the database. Without it, the device passwords are lost.")
		return
	}
	if *hash {
		if err := hashPassword(); err != nil {
			fmt.Fprintln(os.Stderr, "gateway:", err)
			os.Exit(1)
		}
		return
	}
	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	if err := run(*path, *load, *force, *admin, log); err != nil {
		log.Error("gateway stopped", "error", err.Error())
		os.Exit(1)
	}
}

func hashPassword() error {
	fmt.Fprint(os.Stderr, "Password: ")
	p, err := term.ReadPassword(int(os.Stdin.Fd()))
	fmt.Fprintln(os.Stderr)
	if err != nil {
		return err
	}
	if len(p) < 12 {
		return errors.New("use at least 12 characters")
	}
	h, err := gateway.HashPassword(string(p))
	if err == nil {
		fmt.Println(h)
	}
	return err
}

func run(path string, load, force bool, admin string, log *slog.Logger) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	cfg, err := gateway.LoadConfig(path)
	if err != nil {
		return err
	}
	env, err := settings.Load(filepath.Join(filepath.Dir(path), ".env"))
	if err != nil {
		return err
	}
	db, err := store.Open(ctx, cmp.Or(env.Get(settings.DatabaseURL), cfg.DatabaseURL))
	if err != nil {
		return err
	}
	defer db.Close()
	if admin != "" {
		if err := db.MakeAdmin(ctx, admin); err != nil {
			return fmt.Errorf("%s: %w", admin, err)
		}
		log.Info("person is an administrator now", "user", admin)
		return nil
	}
	if load {
		if err := gateway.Import(ctx, cfg, db, force); err != nil {
			return err
		}
		log.Info("imported", "users", len(cfg.Users), "teams", len(cfg.Teams), "devices", len(cfg.Devices))
		return nil
	}
	// The ports first: if another gateway has them, this one must not touch
	// the history.
	l, err := net.Listen("tcp", cfg.Listen)
	if err != nil {
		return err
	}
	defer l.Close()
	var wl net.Listener
	if cfg.Dashboard != "" {
		if wl, err = net.Listen("tcp", cfg.Dashboard); err != nil {
			return err
		}
		defer wl.Close()
	}
	g, err := gateway.New(cfg, db, log)
	if err != nil {
		return err
	}
	if wl != nil {
		log.Info("dashboard listening", "address", wl.Addr().String())
		go func() {
			if err := dashboard.New(cfg, g.Directory(), g, db, log).Serve(ctx, wl); err != nil {
				log.Error("dashboard stopped", "error", err.Error())
			}
		}()
	}
	log.Info("gateway listening", "address", l.Addr().String())
	return g.Serve(ctx, l)
}
