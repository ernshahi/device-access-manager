// Package fakeidp imitates a company's sign-in server (an OpenID Connect
// provider) for the demo and the tests. Never use it for real accounts.
package fakeidp

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"html/template"
	"math/big"
	"net/http"
	"net/url"
	"sync"
	"time"

	"github.com/go-jose/go-jose/v4"
)

// Provider is one imitation company.
type Provider struct {
	Issuer      string // its own address
	ClientID    string
	Secret      string
	RedirectURL string // the only place people are sent back to
	// Check returns the account's identifier, or "" if the password is wrong.
	Check func(name, password string) string
	// Change lets tests spoil an identity before it is signed.
	Change func(claims map[string]any)
	// SignWith replaces the signing key, for tests.
	SignWith *rsa.PrivateKey

	once  sync.Once
	key   *rsa.PrivateKey
	mu    sync.Mutex
	codes map[string]code
}

type code struct {
	subject, nonce, challenge string
	ends                      time.Time
}

var page = template.Must(template.New("").Parse(`<!DOCTYPE html>
<html lang="en"><meta charset="utf-8"><meta name="viewport" content="width=device-width"><title>Demo Company sign-in</title>
<style>
:root { color-scheme: light dark; }
body { font: 16px system-ui, sans-serif; display: grid; place-items: center; min-height: 90vh; }
form { display: grid; gap: 12px; width: min(320px, 90vw); }
input, button { font: inherit; padding: 8px; }
label { display: grid; gap: 4px; }
p { margin: 0; }
</style>
<form method="post"><h1>Demo Company</h1>
<p>An imitation of a company's own sign-in page, for testing.</p>
{{if .}}<p role="alert"><b>That name and password do not match.</b></p>{{end}}
<label>Company user name<input name="name" autocomplete="off" autofocus required></label>
<label>Company password<input name="password" type="password" autocomplete="off" required></label>
<button>Continue</button></form></html>`))

// Handler serves the provider.
func (p *Provider) Handler() http.Handler {
	p.once.Do(func() {
		var err error
		if p.key, err = rsa.GenerateKey(rand.Reader, 2048); err != nil {
			panic(err)
		}
		p.codes = map[string]code{}
	})
	mux := http.NewServeMux()
	mux.HandleFunc("GET /.well-known/openid-configuration", func(w http.ResponseWriter, _ *http.Request) {
		send(w, map[string]any{
			"issuer": p.Issuer, "authorization_endpoint": p.Issuer + "/authorize", "token_endpoint": p.Issuer + "/token",
			"jwks_uri": p.Issuer + "/keys", "response_types_supported": []string{"code"},
			"subject_types_supported": []string{"public"}, "id_token_signing_alg_values_supported": []string{"RS256"},
		})
	})
	mux.HandleFunc("GET /keys", func(w http.ResponseWriter, _ *http.Request) {
		send(w, map[string]any{"keys": []any{map[string]string{
			"kty": "RSA", "use": "sig", "alg": "RS256", "kid": "1",
			"n": base64.RawURLEncoding.EncodeToString(p.key.N.Bytes()),
			"e": base64.RawURLEncoding.EncodeToString(big.NewInt(int64(p.key.E)).Bytes()),
		}}})
	})
	mux.HandleFunc("/authorize", p.authorize)
	mux.HandleFunc("POST /token", p.token)
	return mux
}

func (p *Provider) authorize(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	if q.Get("client_id") != p.ClientID || q.Get("redirect_uri") != p.RedirectURL || q.Get("response_type") != "code" || q.Get("code_challenge_method") != "S256" {
		http.Error(w, "this app is not known here", http.StatusBadRequest)
		return
	}
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; frame-ancestors 'none'; base-uri 'none'")
	subject := ""
	if r.Method == http.MethodPost {
		subject = p.Check(r.PostFormValue("name"), r.PostFormValue("password"))
	}
	if subject == "" {
		page.Execute(w, r.Method == http.MethodPost)
		return
	}
	c := rand.Text()
	p.mu.Lock()
	p.codes[c] = code{subject, q.Get("nonce"), q.Get("code_challenge"), time.Now().Add(time.Minute)}
	p.mu.Unlock()
	http.Redirect(w, r, p.RedirectURL+"?"+url.Values{"code": {c}, "state": {q.Get("state")}}.Encode(), http.StatusSeeOther)
}

func (p *Provider) token(w http.ResponseWriter, r *http.Request) {
	id, secret, ok := r.BasicAuth()
	if !ok {
		id, secret = r.PostFormValue("client_id"), r.PostFormValue("client_secret")
	}
	p.mu.Lock()
	c, found := p.codes[r.PostFormValue("code")]
	delete(p.codes, r.PostFormValue("code")) // each code works once
	p.mu.Unlock()
	sum := sha256.Sum256([]byte(r.PostFormValue("code_verifier")))
	if id != p.ClientID || secret != p.Secret || !found || time.Now().After(c.ends) ||
		r.PostFormValue("redirect_uri") != p.RedirectURL || base64.RawURLEncoding.EncodeToString(sum[:]) != c.challenge {
		http.Error(w, `{"error":"invalid_grant"}`, http.StatusBadRequest)
		return
	}
	now := time.Now()
	claims := map[string]any{"iss": p.Issuer, "aud": p.ClientID, "sub": c.subject, "nonce": c.nonce, "iat": now.Unix(), "exp": now.Add(5 * time.Minute).Unix()}
	if p.Change != nil {
		p.Change(claims)
	}
	key := p.key
	if p.SignWith != nil {
		key = p.SignWith
	}
	token, err := sign(key, claims)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	send(w, map[string]any{"access_token": rand.Text(), "token_type": "Bearer", "expires_in": 300, "id_token": token})
}

func sign(key *rsa.PrivateKey, claims map[string]any) (string, error) {
	s, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: jose.JSONWebKey{Key: key, KeyID: "1"}}, nil)
	if err != nil {
		return "", err
	}
	b, err := json.Marshal(claims)
	if err != nil {
		return "", err
	}
	signed, err := s.Sign(b)
	if err != nil {
		return "", err
	}
	return signed.CompactSerialize()
}

func send(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(v)
}
