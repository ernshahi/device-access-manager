package gateway

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

const vaultTimeout = 10 * time.Second

// Vault says where a secret is in HashiCorp Vault or OpenBao, which answer the
// same requests. It has to be in a key-value store of version 2.
type Vault struct {
	Address   string `json:"address,omitempty"`
	Namespace string `json:"namespace,omitempty"` // only if the company uses them
	Mount     string `json:"mount,omitempty"`     // the key-value store; "secret" if left out
	Path      string `json:"path,omitempty"`      // the secret in it
	Field     string `json:"field,omitempty"`     // the value in the secret; "key" if left out
	CAFile    string `json:"ca_file,omitempty"`   // for a certificate from the company's own authority

	// The gateway signs in with a role (AppRole), or with a token.
	RoleID       string `json:"role_id,omitempty"`
	SecretIDFile string `json:"secret_id_file,omitempty"`
	TokenFile    string `json:"token_file,omitempty"`
}

// read gets the secret. Its errors never contain what Vault answered.
func (v Vault) read(ctx context.Context, resolve func(string) string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, vaultTimeout)
	defer cancel()
	c, err := v.client(resolve)
	if err != nil {
		return "", err
	}
	mount, field := v.Mount, v.Field
	if mount == "" {
		mount = "secret"
	}
	if field == "" {
		field = "key"
	}
	store, err1 := vaultPath(mount)
	path, err2 := vaultPath(v.Path)
	if err := errors.Join(err1, err2); err != nil {
		return "", err
	}

	switch byRole := v.RoleID != "" || v.SecretIDFile != ""; {
	case byRole == (v.TokenFile != ""):
		return "", errors.New("give either role_id and secret_id_file, or token_file")
	case byRole:
		if v.RoleID == "" || v.SecretIDFile == "" {
			return "", errors.New("role_id and secret_id_file belong together")
		}
		id, err := readSecretText(resolve(v.SecretIDFile))
		if err != nil {
			return "", fmt.Errorf("secret_id_file: %w", err)
		}
		var in struct {
			Auth struct {
				Token string `json:"client_token"`
			} `json:"auth"`
		}
		if err := c.do(ctx, http.MethodPost, "auth/approle/login", map[string]string{"role_id": v.RoleID, "secret_id": id}, &in); err != nil {
			return "", fmt.Errorf("sign in: %w", err)
		}
		if c.token = in.Auth.Token; c.token == "" {
			return "", errors.New("sign in: there was no token in the answer")
		}
		// It is not needed again. If this fails, it expires by itself.
		defer c.do(ctx, http.MethodPost, "auth/token/revoke-self", nil, nil)
	default:
		if c.token, err = readSecretText(resolve(v.TokenFile)); err != nil {
			return "", fmt.Errorf("token_file: %w", err)
		}
	}

	var out struct {
		Data struct {
			Data map[string]any `json:"data"`
		} `json:"data"`
	}
	if err := c.do(ctx, http.MethodGet, store+"/data/"+path, nil, &out); err != nil {
		return "", fmt.Errorf("read the secret: %w", err)
	}
	secret, _ := out.Data.Data[field].(string)
	if secret == "" {
		return "", fmt.Errorf("the secret has no text called %q", field)
	}
	return secret, nil
}

// vaultPath makes a path safe to put in an address.
func vaultPath(p string) (string, error) {
	parts := strings.Split(strings.Trim(p, "/"), "/")
	for i, s := range parts {
		if s == "" || s == "." || s == ".." {
			return "", fmt.Errorf("%q is not a path in Vault", p)
		}
		parts[i] = url.PathEscape(s)
	}
	return strings.Join(parts, "/"), nil
}

type vaultClient struct {
	http      *http.Client
	address   string
	namespace string
	token     string
}

func (v Vault) client(resolve func(string) string) (*vaultClient, error) {
	u, err := url.Parse(v.Address)
	if err != nil || u.Host == "" || u.User != nil || strings.Trim(u.Path, "/") != "" || u.RawQuery != "" {
		return nil, errors.New("address has to be like https://vault.example:8200")
	}
	ip := net.ParseIP(u.Hostname())
	if u.Scheme != "https" && !(u.Scheme == "http" && ip != nil && ip.IsLoopback()) {
		return nil, errors.New("address must use https")
	}
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.DisableKeepAlives = true // it is only asked at the start
	if v.CAFile != "" {
		pem, err := os.ReadFile(resolve(v.CAFile))
		if err != nil {
			return nil, fmt.Errorf("ca_file: %w", err)
		}
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM(pem) {
			return nil, errors.New("ca_file has no certificate")
		}
		t.TLSClientConfig = &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}
	}
	return &vaultClient{address: u.Scheme + "://" + u.Host, namespace: v.Namespace, http: &http.Client{
		Transport: t,
		// Following one could give the token to another computer.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}, nil
}

func (c *vaultClient) do(ctx context.Context, method, path string, body, into any) error {
	b := []byte{}
	if body != nil {
		var err error
		if b, err = json.Marshal(body); err != nil {
			return err
		}
	}
	r, err := http.NewRequestWithContext(ctx, method, c.address+"/v1/"+path, bytes.NewReader(b))
	if err != nil {
		return err
	}
	r.Header.Set("X-Vault-Request", "true")
	if c.token != "" {
		r.Header.Set("X-Vault-Token", c.token)
	}
	if c.namespace != "" {
		r.Header.Set("X-Vault-Namespace", c.namespace)
	}
	w, err := c.http.Do(r)
	if err != nil {
		return err
	}
	defer w.Body.Close()
	switch {
	case w.StatusCode >= 200 && w.StatusCode < 300:
	case w.StatusCode == http.StatusForbidden || w.StatusCode == http.StatusBadRequest:
		return fmt.Errorf("Vault refused (%d): check the token or role, and what it may read", w.StatusCode)
	case w.StatusCode == http.StatusNotFound:
		return errors.New("Vault has nothing there (404): check mount and path, and that the store is version 2")
	case w.StatusCode == http.StatusServiceUnavailable:
		return errors.New("Vault is sealed or not ready (503)")
	case w.StatusCode >= 300 && w.StatusCode < 400:
		return fmt.Errorf("Vault sent the gateway to another address (%d): use that one in address", w.StatusCode)
	default:
		return fmt.Errorf("Vault answered with %d", w.StatusCode)
	}
	if into == nil {
		return nil
	}
	if json.NewDecoder(io.LimitReader(w.Body, 1<<20)).Decode(into) != nil {
		return errors.New("the answer was not from Vault")
	}
	return nil
}
