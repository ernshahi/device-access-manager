package gateway

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCompanySignInSettings(t *testing.T) {
	secret := filepath.Join(t.TempDir(), "secret")
	if err := os.WriteFile(secret, []byte("s\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	same := func(p string) string { return p }
	for issuer, ok := range map[string]bool{
		"https://login.example.com/tenant": true,
		"http://127.0.0.1:8223":            true,
		"http://login.example.com":         false, // could be read and changed on the way
		"http://localhost.example.com":     false,
		"login.example.com":                false,
		"":                                 false,
	} {
		c := CompanySignIn{Name: "Example", ClientID: "dam", Issuer: issuer, ClientSecretFile: secret}
		if err := c.Load(same); (err == nil) != ok {
			t.Errorf("issuer %q: %v", issuer, err)
		} else if ok && (c.Secret() != "s" || c.Claim != "sub") {
			t.Errorf("got %+v", c)
		}
	}
	c := CompanySignIn{Name: "Example", ClientID: "dam", Issuer: "https://login.example.com", ClientSecretFile: secret}
	if err := os.Chmod(secret, 0o644); err != nil {
		t.Fatal(err)
	}
	if c.Load(same) == nil {
		t.Error("a secret that others can read was accepted")
	}
}
