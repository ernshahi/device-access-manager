package dashboard

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"

	"device-access-manager/internal/gateway"
	"device-access-manager/internal/store"
)

const (
	attemptCookie = "dam_company_sign_in"
	attemptLasts  = 10 * time.Minute

	// CallbackPath is where the company sends people back to. Register the web
	// app's address followed by this path with the company's provider.
	CallbackPath = "/api/company/callback"
)

// company signs people in with their company account, through OpenID Connect.
// The company checks who they are; the configuration still says what they may do.
type company struct {
	cfg    *gateway.CompanySignIn
	home   string // the web app's own address
	client *http.Client

	mu       sync.Mutex
	provider *oidc.Provider
}

func newCompany(cfg *gateway.Config) *company {
	if cfg.Company == nil {
		return nil
	}
	return &company{cfg: cfg.Company, home: "http://" + cfg.Dashboard, client: &http.Client{Timeout: 3 * time.Second}}
}

// load asks the company's server for its details. That happens at the first
// sign-in, so the gateway can also start while that server is down.
func (c *company) load() (*oidc.Provider, *oauth2.Config, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.provider == nil {
		// Not the request's context: the provider is kept for later requests.
		p, err := oidc.NewProvider(oidc.ClientContext(context.Background(), c.client), c.cfg.Issuer)
		if err != nil {
			return nil, nil, err
		}
		c.provider = p
	}
	return c.provider, &oauth2.Config{
		ClientID: c.cfg.ClientID, ClientSecret: c.cfg.Secret(), Endpoint: c.provider.Endpoint(),
		RedirectURL: c.home + CallbackPath, Scopes: []string{oidc.ScopeOpenID, "profile", "email"},
	}, nil
}

// signInOptions tells the sign-in page which ways there are.
func (s *Server) signInOptions(w http.ResponseWriter, _ *http.Request) {
	name := ""
	if s.company != nil {
		name = s.company.cfg.Name
	}
	send(w, map[string]string{"company": name})
}

// companyStart sends the person to the company's sign-in page.
func (s *Server) companyStart(w http.ResponseWriter, r *http.Request) {
	c := s.company
	if c == nil {
		http.NotFound(w, r)
		return
	}
	// The company sends people back to one address. The cookie below must
	// belong to it too, and localhost and 127.0.0.1 do not share cookies.
	if "http://"+r.Host != c.home {
		http.Redirect(w, r, c.home+r.URL.Path, http.StatusFound)
		return
	}
	_, conf, err := c.load()
	if err != nil {
		s.companyFailed(w, r, "unavailable", err)
		return
	}
	state, nonce, verifier := rand.Text(), rand.Text(), oauth2.GenerateVerifier()
	setAttempt(w, strings.Join([]string{state, nonce, verifier}, "."), int(attemptLasts.Seconds()))
	http.Redirect(w, r, conf.AuthCodeURL(state, oidc.Nonce(nonce), oauth2.S256ChallengeOption(verifier)), http.StatusFound)
}

// companyCallback is where the company sends the person back to.
func (s *Server) companyCallback(w http.ResponseWriter, r *http.Request) {
	if s.company == nil {
		http.NotFound(w, r)
		return
	}
	cookie, err := r.Cookie(attemptCookie)
	setAttempt(w, "", -1)
	if err != nil {
		s.companyFailed(w, r, "again", errors.New("no sign-in was started in this browser"))
		return
	}
	id, err := s.company.identify(r, cookie.Value)
	if err != nil {
		s.companyFailed(w, r, "failed", err)
		return
	}
	name := s.dir.CompanyUser(id)
	if name == "" || len(s.dir.Roles(name)) == 0 {
		s.companyFailed(w, r, "no-role", fmt.Errorf("company account %q has no person with a role here", id))
		return
	}
	if err := s.start(w, r, name, store.Credential{CompanyID: id}); err != nil {
		s.companyFailed(w, r, "failed", err)
		return
	}
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

// identify finishes a sign-in and returns the company's identifier for the person.
func (c *company) identify(r *http.Request, attempt string) (string, error) {
	parts := strings.Split(attempt, ".")
	if len(parts) != 3 {
		return "", errors.New("the sign-in cookie is damaged")
	}
	state, nonce, verifier := parts[0], parts[1], parts[2]
	q := r.URL.Query()
	// Without this, another website could sign someone in as a different person.
	if state == "" || subtle.ConstantTimeCompare([]byte(q.Get("state")), []byte(state)) != 1 {
		return "", errors.New("the answer belongs to another sign-in")
	}
	if e := q.Get("error"); e != "" {
		return "", fmt.Errorf("the company refused: %.100q", e)
	}
	provider, conf, err := c.load()
	if err != nil {
		return "", err
	}
	ctx := oidc.ClientContext(r.Context(), c.client)
	token, err := conf.Exchange(ctx, q.Get("code"), oauth2.VerifierOption(verifier))
	if err != nil {
		return "", fmt.Errorf("exchange: %w", err)
	}
	raw, _ := token.Extra("id_token").(string)
	// Checks the signature, who issued it, that it is for us, and its time.
	idToken, err := provider.Verifier(&oidc.Config{ClientID: c.cfg.ClientID}).Verify(ctx, raw)
	if err != nil {
		return "", err
	}
	if subtle.ConstantTimeCompare([]byte(idToken.Nonce), []byte(nonce)) != 1 {
		return "", errors.New("the identity token belongs to another sign-in")
	}
	var claims map[string]any
	if err := idToken.Claims(&claims); err != nil {
		return "", err
	}
	id, _ := claims[c.cfg.Claim].(string)
	if id == "" {
		return "", fmt.Errorf("the identity token has no %q", c.cfg.Claim)
	}
	// Some companies let people type any email address without checking it.
	if verified, _ := claims["email_verified"].(bool); c.cfg.Claim == "email" && !verified {
		return "", errors.New("the company has not verified the email address")
	}
	return id, nil
}

// companyFailed sends the person back to the sign-in page, which explains the code.
func (s *Server) companyFailed(w http.ResponseWriter, r *http.Request, code string, err error) {
	s.log.Warn("company sign-in failed", "error", err.Error())
	http.Redirect(w, r, "/?sign-in="+code, http.StatusSeeOther)
}

// setAttempt remembers a sign-in that is under way. The cookie is Lax because
// the browser must send it when the company's page leads back here.
func setAttempt(w http.ResponseWriter, value string, maxAge int) {
	// Secure must be added together with HTTPS.
	http.SetCookie(w, &http.Cookie{
		Name: attemptCookie, Value: value, Path: "/api/company", MaxAge: maxAge,
		HttpOnly: true, SameSite: http.SameSiteLaxMode,
	})
}
