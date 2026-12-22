// Command demo runs the gateway and the web app in front of two imitation
// devices on this computer. Everything is kept in the demo's folder. Delete the
// folder to start again from nothing.
package main

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"encoding/pem"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"golang.org/x/crypto/ssh"

	"device-access-manager/internal/dashboard"
	"device-access-manager/internal/fakedevice"
	"device-access-manager/internal/fakeidp"
	"device-access-manager/internal/gateway"
	"device-access-manager/internal/localpg"
	"device-access-manager/internal/settings"
	"device-access-manager/internal/store"
)

func main() {
	port := flag.Int("port", 2222, "port for the gateway on 127.0.0.1")
	webPort := flag.Int("web-port", 8222, "port for the dashboard on 127.0.0.1")
	companyPort := flag.Int("company-port", 8223, "port for the imitation company sign-in on 127.0.0.1")
	dir := flag.String("dir", "demo-data", "folder for the demo's keys and recordings")
	flag.Parse()
	if err := run(*port, *webPort, *companyPort, *dir); err != nil {
		fmt.Fprintln(os.Stderr, "demo:", err)
		os.Exit(1)
	}
}

func run(port, webPort, companyPort int, dir string) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// Take the port first, so a second demo cannot replace the first one's keys.
	addr := fmt.Sprintf("127.0.0.1:%d", port)
	l, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	defer l.Close()
	webAddr := fmt.Sprintf("127.0.0.1:%d", webPort)
	wl, err := net.Listen("tcp", webAddr)
	if err != nil {
		return err
	}
	defer wl.Close()
	cl, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", companyPort))
	if err != nil {
		return err
	}
	defer cl.Close()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	write := func(name string, data []byte) error {
		path := filepath.Join(dir, name)
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return err
		}
		return os.WriteFile(path, data, 0o600)
	}

	gatewayKey, gatewayPEM, err := keptKey(dir, "gateway_key")
	if err != nil {
		return err
	}
	files := map[string][]byte{
		"gateway_key": gatewayPEM,
		"known_hosts": fmt.Appendf(nil, "[127.0.0.1]:%d %s\n", port, public(gatewayKey)),
	}
	cfg := gateway.Config{
		Listen: addr, Dashboard: webAddr, HostKeyFile: "gateway_key", RecordingsDir: "recordings", EncryptionKey: gateway.KeySource{File: "encryption_key"},
		Company: &gateway.CompanySignIn{
			Name: "Demo Company", Issuer: "http://" + cl.Addr().String(), ClientID: "device-access-manager", ClientSecretFile: "company_secret",
		},
	}
	companySecret := rand.Text()
	files["company_secret"] = []byte(companySecret)

	url, stopDatabase, err := database(dir)
	if err != nil {
		return err
	}
	defer stopDatabase()
	db, err := store.Open(ctx, url)
	if err != nil {
		return err
	}
	defer db.Close()
	// Before anything is changed, in case another demo uses the same database.
	if err := db.OnlyGateway(ctx); err != nil {
		return err
	}
	before, _, err := db.Directory(ctx)
	if err != nil {
		return err
	}
	// People are only made once. After that, they are managed in the web app.
	if len(before.Users) == 0 {
		if err := addPeople(&cfg, dir, files); err != nil {
			return err
		}
	}
	for _, d := range []gateway.DeviceEntry{
		{Device: gateway.Device{Name: "router1", Vendor: "Cisco (imitation)", Site: "north", Owner: "North network"}},
		{Device: gateway.Device{Name: "router2", Vendor: "Cisco (imitation)", Site: "south", Owner: "South network"}},
	} {
		for _, old := range before.Devices {
			if old.Name == d.Name {
				d.Vendor, d.Site, d.Owner = old.Vendor, old.Site, old.Owner // may have been changed in the web app
			}
		}
		key, _, err := newKey()
		if err != nil {
			return err
		}
		dl, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			return err
		}
		defer dl.Close()
		password := rand.Text()
		device := &fakedevice.Device{Name: d.Name, Username: "gateway", Password: password, HostKey: key}
		go device.Serve(dl)
		d.Address, d.Username, d.HostKey = dl.Addr().String(), "gateway", public(key)
		d.PasswordFile = d.Name + "_password"
		files[d.PasswordFile] = []byte(password + "\n")
		cfg.Devices = append(cfg.Devices, d)
	}
	// Devices that were added in the web app stay.
	for _, old := range before.Devices {
		if !slices.ContainsFunc(cfg.Devices, func(d gateway.DeviceEntry) bool { return d.Name == old.Name }) {
			old.SealedPassword = nil
			cfg.Devices = append(cfg.Devices, gateway.DeviceEntry{Device: old})
		}
	}
	if files["gateway.json"], err = json.MarshalIndent(cfg, "", "  "); err != nil {
		return err
	}
	for name, data := range files {
		if err := write(name, data); err != nil {
			return err
		}
	}

	keyFile := filepath.Join(dir, cfg.EncryptionKey.File)
	if _, err := os.Stat(keyFile); os.IsNotExist(err) {
		if err := gateway.NewEncryptionKey(keyFile); err != nil {
			return err
		}
	}
	loaded, err := gateway.LoadConfig(filepath.Join(dir, "gateway.json"))
	if err != nil {
		return err
	}
	log := slog.New(slog.NewTextHandler(os.Stdout, nil))
	// The imitation devices are new each time. The list has all others too, so
	// this undoes nothing.
	if err := gateway.Import(ctx, loaded, db, true); err != nil {
		return err
	}
	// The gateway has the device passwords in the database now.
	for _, d := range cfg.Devices {
		if d.PasswordFile == "" {
			continue
		}
		if err := os.Remove(filepath.Join(dir, d.PasswordFile)); err != nil {
			return err
		}
	}
	g, err := gateway.New(loaded, db, log)
	if err != nil {
		return err
	}
	go dashboard.New(loaded, g.Directory(), g, db, log).Serve(ctx, wl)
	idp := &fakeidp.Provider{
		Issuer: loaded.Company.Issuer, ClientID: loaded.Company.ClientID, Secret: companySecret,
		RedirectURL: "http://" + webAddr + dashboard.CallbackPath,
		Check: func(name, password string) string {
			if _, ok := g.Directory().CheckPassword(name, password); !ok {
				return ""
			}
			return "account-of-" + name
		},
	}
	go http.Serve(cl, idp.Handler())
	fmt.Printf("Web app: http://%s   Names and passwords: %s\n\n"+
		"1. Sign in as alice and ask for router1.\n"+
		"2. Sign in as paul, in a private window, and approve it. Paul's team owns router1.\n"+
		"   Petra's owns router2, and sam can decide on every device.\n"+
		"3. Connect from another terminal in this folder with the first command below.\n"+
		"4. Sign in as olivia to see the session, and play its recording under Past sessions once it has ended.\n"+
		"5. Sign in as ada to manage people, teams and devices.\n\n"+
		"\"Sign in with Demo Company\" takes the same names and passwords, on an imitation company page.\n\n",
		webAddr, filepath.Join(dir, "passwords.txt"))
	for _, who := range [][2]string{{"alice", "router1"}, {"bob", "router2"}} {
		fmt.Printf("ssh -F /dev/null -i %s -o IdentitiesOnly=yes -o UserKnownHostsFile=%s -p %d %s@%s@127.0.0.1\n\n",
			filepath.Join(dir, who[0]+"_key"), filepath.Join(dir, "known_hosts"), port, who[0], who[1])
	}
	fmt.Print("Press Ctrl+C here to stop.\n\n")
	return g.Serve(ctx, l)
}

// database returns the address in DEMO_DATABASE_URL, if it is set in the
// environment or in .env. Otherwise it starts a PostgreSQL that is only for the
// demo.
func database(dir string) (url string, stop func(), err error) {
	env, err := settings.Load(".env")
	if err != nil {
		return "", nil, err
	}
	if url := env.Get(settings.DemoDatabaseURL); url != "" {
		return url, func() {}, nil
	}
	pg, err := localpg.Start(filepath.Join(dir, "database"))
	if err != nil {
		return "", nil, err
	}
	return pg.URL("postgres"), pg.Stop, nil
}

// addPeople makes the demo's first people and teams.
func addPeople(cfg *gateway.Config, dir string, files map[string][]byte) error {
	for _, name := range []string{"alice", "bob"} {
		key, pem, err := keptKey(dir, name+"_key")
		if err != nil {
			return err
		}
		files[name+"_key"] = pem
		cfg.Users = append(cfg.Users, gateway.User{Name: name, Roles: []gateway.Role{gateway.RoleEngineer}, AuthorizedKey: public(key)})
	}
	for _, p := range []struct {
		name string
		role gateway.Role
	}{
		{"paul", gateway.RoleApprover}, {"petra", gateway.RoleApprover}, {"sam", gateway.RoleApprover},
		{"olivia", gateway.RoleOperator}, {"ada", gateway.RoleAdmin},
	} {
		cfg.Users = append(cfg.Users, gateway.User{Name: p.name, Roles: []gateway.Role{p.role}})
	}
	cfg.Teams = []gateway.Team{
		{Name: "North network", Members: []string{"paul"}},
		{Name: "South network", Members: []string{"petra"}},
		{Name: "Security", Members: []string{"sam"}, AllDevices: true},
	}
	var passwords strings.Builder
	for i := range cfg.Users {
		u := &cfg.Users[i]
		u.CompanyID = "account-of-" + u.Name
		password := rand.Text()
		var err error
		if u.PasswordHash, err = gateway.HashPassword(password); err != nil {
			return err
		}
		fmt.Fprintf(&passwords, "%-7s %-9s %s\n", u.Name, u.Roles[0], password)
	}
	files["passwords.txt"] = []byte(passwords.String())
	return nil
}

// keptKey returns the key in the file from last time, or a new one.
func keptKey(dir, name string) (ssh.Signer, []byte, error) {
	b, err := os.ReadFile(filepath.Join(dir, name))
	if os.IsNotExist(err) {
		return newKey()
	}
	if err != nil {
		return nil, nil, err
	}
	signer, err := ssh.ParsePrivateKey(b)
	return signer, b, err
}

func newKey() (ssh.Signer, []byte, error) {
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, nil, err
	}
	block, err := ssh.MarshalPrivateKey(key, "device-access-manager demo")
	if err != nil {
		return nil, nil, err
	}
	signer, err := ssh.NewSignerFromKey(key)
	return signer, pem.EncodeToMemory(block), err
}

func public(s ssh.Signer) string {
	return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(s.PublicKey())))
}
