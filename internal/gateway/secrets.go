package gateway

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"

	"device-access-manager/internal/store"
)

// Device passwords are kept in the database, encrypted with AES-256-GCM. The
// key is kept somewhere else, so that a copy of the database alone gives none of
// them away.

// KeySource says where the encryption key is. Without it, the device passwords
// in the database are lost, so keep a copy, but not with the database.
//
// To add a source, add its settings here and a case to read.
type KeySource struct {
	From  string `json:"from,omitempty"` // "file", also if it is left out, or "vault"
	File  string `json:"file,omitempty"`
	Vault        // settings for "vault"
}

// read gets the key from the chosen source, and never from another one.
func (k KeySource) read(ctx context.Context, resolve func(string) string) (string, error) {
	switch k.From {
	case "", "file":
		if k.File == "" || k.Vault != (Vault{}) {
			return "", errors.New(`give only file, or set from to "vault"`)
		}
		return readSecretText(resolve(k.File))
	case "vault":
		if k.File != "" {
			return "", errors.New(`file cannot be used when from is "vault"`)
		}
		return k.Vault.read(ctx, resolve)
	}
	return "", fmt.Errorf("from is %q, but only file and vault are known", k.From)
}

// sealVersion is the first byte of every sealed password, so that the way of
// sealing can change later.
const sealVersion = 1

// NewEncryptionKey writes a new key to a file that does not exist yet.
func NewEncryptionKey(path string) error {
	key := make([]byte, 32)
	rand.Read(key)
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, err = f.WriteString(base64.StdEncoding.EncodeToString(key) + "\n")
	return errors.Join(err, f.Sync(), f.Close())
}

func parseEncryptionKey(text string) (cipher.AEAD, error) {
	key, err := base64.StdEncoding.DecodeString(strings.TrimSpace(text))
	if err != nil || len(key) != 32 {
		return nil, errors.New("this is not a key made with -new-key")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCMWithRandomNonce(block)
}

// boundTo is what a sealed password belongs to. Someone who can change the
// database, but has no key, cannot use the password for another device or have
// it sent to another address.
func boundTo(d *Device) []byte {
	b, _ := json.Marshal([]string{d.Name, d.Address, d.Username, d.HostKey}) // strings always work
	return b
}

func seal(key cipher.AEAD, d *Device, password string) []byte {
	return key.Seal([]byte{sealVersion}, nil, []byte(password), boundTo(d))
}

func unseal(key cipher.AEAD, d *Device) (string, error) {
	if len(d.SealedPassword) == 0 || d.SealedPassword[0] != sealVersion {
		return "", errors.New("the password is missing or was sealed in an unknown way")
	}
	b, err := key.Open(nil, nil, d.SealedPassword[1:], boundTo(d))
	if err != nil {
		return "", errors.New("the password cannot be decrypted: the key is another one, or the device was changed without it")
	}
	return string(b), nil
}

// SealPassword encrypts a device's password for the database.
func (c *Config) SealPassword(name string, d store.DeviceDetails, password string) []byte {
	return seal(c.key, &Device{Name: name, Address: d.Address, Username: d.Username, HostKey: d.HostKey}, password)
}
