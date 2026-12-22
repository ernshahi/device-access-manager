package gateway

import (
	"bytes"
	"crypto/cipher"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"device-access-manager/internal/storetest"
)

func testKey(t *testing.T) cipher.AEAD {
	t.Helper()
	path := filepath.Join(t.TempDir(), "key")
	if err := NewEncryptionKey(path); err != nil {
		t.Fatal(err)
	}
	if NewEncryptionKey(path) == nil {
		t.Fatal("an existing key was replaced")
	}
	text, err := KeySource{File: path}.read(t.Context(), func(p string) string { return p })
	if err != nil {
		t.Fatal(err)
	}
	k, err := parseEncryptionKey(text)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func TestSealedPasswords(t *testing.T) {
	key := testKey(t)
	d := Device{Name: "r1", Address: "192.0.2.1:22", Username: "gw", HostKey: "hk"}
	d.SealedPassword = seal(key, &d, devicePassword)
	if pw, err := unseal(key, &d); err != nil || pw != devicePassword {
		t.Fatalf("%q, %v", pw, err)
	}
	if bytes.Contains(d.SealedPassword, []byte(devicePassword)) || bytes.Equal(d.SealedPassword, seal(key, &d, devicePassword)) {
		t.Error("the password can be seen, or compared with another")
	}
	if _, err := unseal(testKey(t), &d); err == nil {
		t.Error("another key opened it")
	}
	for name, change := range map[string]func(*Device){
		"other device":   func(d *Device) { d.Name = "r2" },
		"other address":  func(d *Device) { d.Address = "198.51.100.1:22" },
		"other account":  func(d *Device) { d.Username = "root" },
		"other host key": func(d *Device) { d.HostKey = "x" },
		"damaged": func(d *Device) {
			d.SealedPassword = append(bytes.Clone(d.SealedPassword[:20]), d.SealedPassword[21:]...)
		},
		"missing": func(d *Device) { d.SealedPassword = nil },
	} {
		c := d
		change(&c)
		if _, err := unseal(key, &c); err == nil {
			t.Errorf("%s: opened", name)
		}
	}
}

// Someone who can only write to the database must not get the password by
// sending the gateway to a device of their own.
func TestRedirectedDeviceGetsNoPassword(t *testing.T) {
	t.Parallel()
	e := start(t, time.Minute, nil)
	logins := e.device.Logins()
	storetest.Exec(t, e.dbURL, `UPDATE devices SET username = 'other'`)
	eventually(t, "the change", func() bool { return e.g.dir.Device("router1").Username == "other" })
	sh := e.shell(t)
	if err := sh.wait(t, 5*time.Second); err == nil || !strings.Contains(sh.out.String(), "could not log in") {
		t.Errorf("%v, output: %q", err, sh.out)
	}
	if e.device.Logins() != logins || !strings.Contains(e.logs.String(), "cannot be decrypted") {
		t.Error("the gateway tried to log in")
	}
}
