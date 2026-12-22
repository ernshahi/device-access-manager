package gateway

import (
	"path/filepath"
	"testing"

	"device-access-manager/internal/store"
)

func TestPasswordFromTheDevicesPageCanBeUsed(t *testing.T) {
	c := &Config{EncryptionKey: KeySource{File: filepath.Join(t.TempDir(), "key")}}
	if err := NewEncryptionKey(c.EncryptionKey.File); err != nil {
		t.Fatal(err)
	}
	if err := c.LoadKey(); err != nil {
		t.Fatal(err)
	}
	d := store.DeviceDetails{Address: "192.0.2.1:22", Username: "gw", HostKey: "hk"}
	sealed := c.SealPassword("r1", d, devicePassword)
	if pw, err := unseal(c.key, &Device{Name: "r1", Address: d.Address, Username: d.Username, HostKey: d.HostKey, SealedPassword: sealed}); err != nil || pw != devicePassword {
		t.Errorf("%q, %v", pw, err)
	}
}
