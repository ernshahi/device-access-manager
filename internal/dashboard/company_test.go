package dashboard

import (
	"crypto/rand"
	"crypto/rsa"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"device-access-manager/internal/fakeidp"
	"device-access-manager/internal/gateway"
	"device-access-manager/internal/store"
)

const home = "http://127.0.0.1:8222"

// withCompany turns on company sign-in with an imitation company.
func withCompany(t *testing.T) (*Server, *fakeidp.Provider) {
	t.Helper()
	s := newServer(t)
	idp := &fakeidp.Provider{ClientID: "dam", Secret: "client-secret", RedirectURL: home + CallbackPath,
		Check: func(name, _ string) string { return "id-" + name }}
	srv := httptest.NewServer(idp.Handler())
	t.Cleanup(srv.Close)
	idp.Issuer = srv.URL
	change(s, func(d *store.Directory) {
		for i := range d.Users {
			d.Users[i].CompanyID = "id-" + d.Users[i].Name
		}
	})
	s.cfg.Dashboard = "127.0.0.1:8222"
	s.cfg.Company = companyConfig(t, srv.URL, idp.Secret)
	s.company = newCompany(s.cfg)
	return s, idp
}

// companyConfig goes through the real configuration file, which reads the secret.
func companyConfig(t *testing.T, issuer, secret string) *gateway.CompanySignIn {
	t.Helper()
	path := filepath.Join(t.TempDir(), "secret")
	if err := os.WriteFile(path, []byte(secret+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	c := &gateway.CompanySignIn{Name: "Example Telecom", Issuer: issuer, ClientID: "dam", ClientSecretFile: path}
	if err := c.Load(func(p string) string { return p }); err != nil {
		t.Fatal(err)
	}
	return c
}

// begin starts a sign-in and returns the attempt cookie and the company's page.
func begin(t *testing.T, s *Server) (*http.Cookie, string) {
	t.Helper()
	w := do(s, "GET", "/api/company/start", nil, nil)
	if w.Code != http.StatusFound || len(w.Result().Cookies()) != 1 {
		t.Fatalf("start: %d %s", w.Code, w.Header().Get("Location"))
	}
	c := w.Result().Cookies()[0]
	if !c.HttpOnly || c.SameSite != http.SameSiteLaxMode {
		t.Errorf("cookie is not protected: %v", c)
	}
	return c, w.Header().Get("Location")
}

// atCompany signs in at the company and returns the path it leads back to.
func atCompany(t *testing.T, page, name string) string {
	t.Helper()
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	r, err := client.PostForm(page, url.Values{"name": {name}, "password": {"x"}})
	if err != nil {
		t.Fatal(err)
	}
	r.Body.Close()
	back, ok := strings.CutPrefix(r.Header.Get("Location"), home)
	if !ok {
		t.Fatalf("company answered %d, to %q", r.StatusCode, r.Header.Get("Location"))
	}
	return back
}

// signedInAs returns the name behind the answer's session cookie, or "".
func signedInAs(s *Server, w *httptest.ResponseRecorder) string {
	for _, c := range w.Result().Cookies() {
		if c.Name == cookieName {
			r := httptest.NewRequest("GET", "/", nil)
			r.AddCookie(c)
			return who(s, r)
		}
	}
	return ""
}

func TestCompanySignIn(t *testing.T) {
	t.Parallel()
	s, _ := withCompany(t)
	if w := do(s, "GET", "/api/sign-in-options", nil, nil); !strings.Contains(w.Body.String(), "Example Telecom") {
		t.Errorf("options: %s", w.Body)
	}
	c, page := begin(t, s)
	back := atCompany(t, page, "olivia")
	w := do(s, "GET", back, nil, with(c))
	if who := signedInAs(s, w); who != "olivia" || w.Header().Get("Location") != "/" {
		t.Fatalf("signed in as %q, sent to %q", who, w.Header().Get("Location"))
	}
	// The same answer must not work a second time.
	if who := signedInAs(s, do(s, "GET", back, nil, with(c))); who != "" {
		t.Errorf("a used answer signed in %q", who)
	}
}

func TestCompanySignInKeepsToOneAddress(t *testing.T) {
	t.Parallel()
	s, _ := withCompany(t)
	w := do(s, "GET", "/api/company/start", nil, func(r *http.Request) { r.Host = "localhost:8222" })
	if got := w.Header().Get("Location"); got != home+"/api/company/start" || len(w.Result().Cookies()) != 0 {
		t.Errorf("sent to %q", got)
	}
}

func TestRefusedCompanySignIns(t *testing.T) {
	t.Parallel()
	other, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	set := func(name string, v any) func(*Server, *fakeidp.Provider) {
		return func(_ *Server, p *fakeidp.Provider) { p.Change = func(c map[string]any) { c[name] = v } }
	}
	claim := func(name string, more map[string]any) func(*Server, *fakeidp.Provider) {
		return func(s *Server, p *fakeidp.Provider) {
			s.cfg.Company.Claim = name
			p.Change = func(c map[string]any) {
				for k, v := range more {
					c[k] = v
				}
			}
		}
	}
	for name, tc := range map[string]struct {
		who     string
		prepare func(*Server, *fakeidp.Provider)
		want    string
	}{
		"unknown account":    {"stranger", nil, "no-role"},
		"no role":            {"newcomer", nil, "no-role"},
		"forged signature":   {"olivia", func(_ *Server, p *fakeidp.Provider) { p.SignWith = other }, "failed"},
		"other issuer":       {"olivia", set("iss", "https://evil.example"), "failed"},
		"for another app":    {"olivia", set("aud", "other-app"), "failed"},
		"expired":            {"olivia", set("exp", 1000), "failed"},
		"of another sign-in": {"olivia", set("nonce", "other"), "failed"},
		"without the claim":  {"olivia", claim("oid", nil), "failed"},
		"unverified email":   {"olivia", claim("email", map[string]any{"email": "id-olivia"}), "failed"},
		"email said false":   {"olivia", claim("email", map[string]any{"email": "id-olivia", "email_verified": false}), "failed"},
		"wrong app secret":   {"olivia", func(_ *Server, p *fakeidp.Provider) { p.Secret = "changed" }, "failed"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s, idp := withCompany(t)
			if tc.prepare != nil {
				tc.prepare(s, idp)
			}
			c, page := begin(t, s)
			w := do(s, "GET", atCompany(t, page, tc.who), nil, with(c))
			if who := signedInAs(s, w); who != "" || w.Header().Get("Location") != "/?sign-in="+tc.want {
				t.Errorf("signed in as %q, sent to %q", who, w.Header().Get("Location"))
			}
		})
	}
	t.Run("verified email works", func(t *testing.T) {
		t.Parallel()
		s, idp := withCompany(t)
		claim("email", map[string]any{"email": "id-olivia", "email_verified": true})(s, idp)
		c, page := begin(t, s)
		if who := signedInAs(s, do(s, "GET", atCompany(t, page, "olivia"), nil, with(c))); who != "olivia" {
			t.Errorf("signed in as %q", who)
		}
	})
}

func TestMixedUpCompanyAnswers(t *testing.T) {
	t.Parallel()
	s, _ := withCompany(t)
	mine, _ := begin(t, s)
	_, theirs := begin(t, s)
	back := atCompany(t, theirs, "olivia")
	for name, tc := range map[string]struct {
		path   string
		change func(*http.Request)
		want   string
	}{
		"no cookie":               {back, nil, "again"},
		"another browser's":       {back, with(mine), "failed"},
		"no state":                {CallbackPath + "?code=x", with(mine), "failed"},
		"damaged cookie":          {back, with(&http.Cookie{Name: attemptCookie, Value: "x"}), "failed"},
		"empty cookie, and state": {CallbackPath + "?code=x&state=", with(&http.Cookie{Name: attemptCookie, Value: ".."}), "failed"},
		"company refused":         {CallbackPath + "?error=access_denied&state=" + strings.Split(mine.Value, ".")[0], with(mine), "failed"},
	} {
		w := do(s, "GET", tc.path, nil, tc.change)
		if who := signedInAs(s, w); who != "" || w.Header().Get("Location") != "/?sign-in="+tc.want {
			t.Errorf("%s: signed in as %q, sent to %q", name, who, w.Header().Get("Location"))
		}
	}
}

func TestCompanyServerDown(t *testing.T) {
	t.Parallel()
	s, idp := withCompany(t)
	down := httptest.NewServer(nil)
	down.Close()
	working := s.cfg.Company.Issuer
	s.cfg.Company.Issuer = down.URL
	if got := do(s, "GET", "/api/company/start", nil, nil).Header().Get("Location"); got != "/?sign-in=unavailable" {
		t.Errorf("sent to %q", got)
	}
	expect(t, "password meanwhile", login(s, "olivia", password), http.StatusNoContent)
	// It works again without a restart.
	s.cfg.Company.Issuer = working
	if _, page := begin(t, s); !strings.HasPrefix(page, idp.Issuer) {
		t.Errorf("sent to %q", page)
	}
}

func TestCompanySignInTurnedOff(t *testing.T) {
	t.Parallel()
	s := newServer(t)
	expect(t, "start", do(s, "GET", "/api/company/start", nil, nil), http.StatusNotFound)
	expect(t, "callback", do(s, "GET", CallbackPath, nil, nil), http.StatusNotFound)
}

// who returns the name of the person signed in with this request, or "".
func who(s *Server, r *http.Request) string {
	in, err := s.signedIn(r)
	if err != nil || in == nil {
		return ""
	}
	return in.User
}
