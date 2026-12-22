package gateway

import (
	"fmt"
	"net"
	"net/url"
)

// CompanySignIn lets people sign in to the web app with their company account,
// through any OpenID Connect provider such as Entra ID, Okta or Keycloak.
type CompanySignIn struct {
	Name             string `json:"name"`   // shown on the sign-in button
	Issuer           string `json:"issuer"` // the provider's address
	ClientID         string `json:"client_id"`
	ClientSecretFile string `json:"client_secret_file"`
	// Claim is the part of the identity that is compared with a user's
	// company_id. The default, "sub", never changes for a person. Entra ID
	// administrators may prefer "oid".
	Claim string `json:"claim,omitempty"`

	secret string
}

// Secret returns the client secret read from ClientSecretFile.
func (c *CompanySignIn) Secret() string { return c.secret }

// Load checks the settings and reads the client secret.
func (c *CompanySignIn) Load(resolve func(string) string) error {
	if c.Name == "" || c.ClientID == "" {
		return fmt.Errorf("name and client_id are needed")
	}
	u, err := url.Parse(c.Issuer)
	if err != nil || u.Host == "" {
		return fmt.Errorf("issuer %q is not a web address", c.Issuer)
	}
	ip := net.ParseIP(u.Hostname())
	if u.Scheme != "https" && !(u.Scheme == "http" && ip != nil && ip.IsLoopback()) {
		return fmt.Errorf("issuer must use https")
	}
	if c.Claim == "" {
		c.Claim = "sub"
	}
	if c.secret, err = readSecretText(resolve(c.ClientSecretFile)); err != nil {
		return fmt.Errorf("client_secret_file: %w", err)
	}
	return nil
}
