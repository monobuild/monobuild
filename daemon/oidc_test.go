package daemon

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"maps"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/monobuild/monobuild/api"
)

// fakeIssuer is an OpenID Connect provider with one key, after the one of tikmar. It sends an ID token for sub
// with the nonce of the login and idGroups, and infoGroups from userinfo.
type fakeIssuer struct {
	*httptest.Server
	key                  *rsa.PrivateKey
	sub                  string
	idGroups, infoGroups []string
	claims               map[string]any
	nonce, challenge     string
	badNonce             bool
}

func newFakeIssuer(t *testing.T) *fakeIssuer {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeIssuer{key: key, sub: "alice-sub"}
	mux := http.NewServeMux()
	f.Server = httptest.NewServer(mux)
	t.Cleanup(f.Close)
	mux.HandleFunc("GET /.well-known/openid-configuration", func(w http.ResponseWriter, r *http.Request) {
		sendJSON(w, map[string]any{
			"issuer": f.URL, "authorization_endpoint": f.URL + "/authorize", "token_endpoint": f.URL + "/token",
			"jwks_uri": f.URL + "/keys", "userinfo_endpoint": f.URL + "/userinfo",
			"id_token_signing_alg_values_supported": []string{"RS256"},
		})
	})
	mux.HandleFunc("GET /keys", func(w http.ResponseWriter, r *http.Request) {
		sendJSON(w, map[string]any{"keys": []map[string]string{{
			"kty": "RSA", "kid": "k", "alg": "RS256", "use": "sig",
			"n": b64(key.N.Bytes()), "e": b64(big.NewInt(int64(key.E)).Bytes()),
		}}})
	})
	mux.HandleFunc("POST /token", func(w http.ResponseWriter, r *http.Request) {
		sum := sha256.Sum256([]byte(r.PostFormValue("code_verifier")))
		if r.PostFormValue("code") != "code" || b64(sum[:]) != f.challenge {
			http.Error(w, `{"error":"invalid_grant"}`, http.StatusBadRequest)
			return
		}
		sendJSON(w, map[string]any{"access_token": "at", "token_type": "Bearer", "id_token": f.idToken(t)})
	})
	mux.HandleFunc("GET /userinfo", func(w http.ResponseWriter, r *http.Request) {
		sendJSON(w, map[string]any{"sub": f.sub, "groups": f.infoGroups})
	})
	return f
}

func (f *fakeIssuer) idToken(t *testing.T) string {
	header, _ := json.Marshal(map[string]string{"alg": "RS256", "kid": "k", "typ": "JWT"})
	nonce := f.nonce
	if f.badNonce {
		nonce = "other"
	}
	c := map[string]any{
		"iss": f.URL, "sub": f.sub, "aud": "monobuild", "nonce": nonce, "groups": f.idGroups,
		"iat": time.Now().Unix(), "exp": time.Now().Add(time.Minute).Unix(),
	}
	maps.Copy(c, f.claims)
	claims, _ := json.Marshal(c)
	signed := b64(header) + "." + b64(claims)
	sum := sha256.Sum256([]byte(signed))
	sig, err := rsa.SignPKCS1v15(rand.Reader, f.key, crypto.SHA256, sum[:])
	if err != nil {
		t.Fatal(err)
	}
	return signed + "." + b64(sig)
}

func b64(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

func sendJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

// startOIDC starts a daemon with the remote listener and the OpenID Connect login at issuer
func startOIDC(t *testing.T, issuer string) (address string, roots *x509.CertPool, token string) {
	t.Helper()
	certFile, keyFile, roots := selfSigned(t, t.TempDir())
	token, hash := NewToken()
	group := "builders"
	d := startDaemon(t, func(cfg *Config) {
		cfg.Remote = RemoteConfig{Listen: "127.0.0.1:0", TLSCert: certFile, TLSKey: keyFile, Tokens: []TokenConfig{{Name: "laptop", SHA256: hash}}}
		cfg.Web.OIDC = &OIDCConfig{Issuer: issuer, ClientID: "monobuild", RedirectURL: "https://monobuild.test/auth/callback",
			Group: &group, Scopes: []string{"openid", "groups"}}
	})
	info, err := api.NewClient(d.socket).Info(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return info.RemoteURL, roots, token
}

func cookieNamed(resp *http.Response, name string) *http.Cookie {
	for _, c := range resp.Cookies() {
		if c.Name == name {
			return c
		}
	}
	return nil
}

// oidcLogin runs the login up to the callback; it returns the response of the callback
func oidcLogin(t *testing.T, client *http.Client, address string, f *fakeIssuer, state string) (*http.Response, string) {
	t.Helper()
	resp, _ := browse(t, client, http.MethodGet, address+"/auth/login", nil, nil)
	if resp.StatusCode != http.StatusFound {
		t.Fatalf("start: %d", resp.StatusCode)
	}
	to, err := url.Parse(resp.Header.Get("Location"))
	if err != nil || !strings.HasPrefix(to.String(), f.URL+"/authorize") {
		t.Fatalf("start redirects to %q", resp.Header.Get("Location"))
	}
	q := to.Query()
	if q.Get("code_challenge_method") != "S256" || q.Get("redirect_uri") != "https://monobuild.test/auth/callback" {
		t.Fatalf("authorize query %v", q)
	}
	f.challenge, f.nonce = q.Get("code_challenge"), q.Get("nonce")
	cookie := cookieNamed(resp, oidcCookie)
	if cookie == nil || !cookie.Secure || !cookie.HttpOnly || cookie.SameSite != http.SameSiteLaxMode {
		t.Fatalf("state cookie %+v", cookie)
	}
	if state == "" {
		state = q.Get("state")
	}
	callback := address + "/auth/callback?" + url.Values{"code": {"code"}, "state": {state}}.Encode()
	return browse(t, client, http.MethodGet, callback, nil, map[string]string{"Cookie": cookie.Name + "=" + cookie.Value})
}

func TestOIDCLogin(t *testing.T) {
	f := newFakeIssuer(t)
	f.idGroups, f.claims = []string{"builders"}, map[string]any{"preferred_username": "alice"}
	address, roots, token := startOIDC(t, f.URL)
	client := browser(roots)

	if resp, _ := browse(t, client, http.MethodGet, address+"/", nil, nil); resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/login" {
		t.Fatalf("without a session: %d %s", resp.StatusCode, resp.Header.Get("Location"))
	}
	if _, body := browse(t, client, http.MethodGet, address+"/login", nil, nil); !strings.Contains(body, "single sign-on") || strings.Contains(body, `name="token"`) {
		t.Fatalf("login page:\n%s", body)
	}
	// the token login of the web UI is gone; the API keeps its bearer tokens
	if resp, _ := browse(t, client, http.MethodPost, address+"/login", url.Values{"token": {token}}, nil); resp.StatusCode == http.StatusSeeOther {
		t.Fatal("the token login still works")
	}
	api, err := api.NewRemoteClient(address, token, roots)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := api.Info(t.Context()); err != nil {
		t.Fatalf("API with bearer token: %v", err)
	}

	resp, _ := oidcLogin(t, client, address, f, "")
	session := cookieNamed(resp, sessionCookie)
	if resp.StatusCode != http.StatusSeeOther || session == nil || session.SameSite != http.SameSiteLaxMode {
		t.Fatalf("callback: %d, session %+v", resp.StatusCode, session)
	}
	header := map[string]string{"Cookie": session.Name + "=" + session.Value}
	if resp, body := browse(t, client, http.MethodGet, address+"/", nil, header); resp.StatusCode != http.StatusOK || !strings.Contains(body, "signed in as alice") {
		t.Fatalf("with session: %d\n%s", resp.StatusCode, body)
	}
}

func TestOIDCLoginFails(t *testing.T) {
	f := newFakeIssuer(t)
	address, roots, _ := startOIDC(t, f.URL)
	client := browser(roots)
	for name, c := range map[string]struct {
		setup  func()
		state  string
		status int
		text   string
	}{
		"wrong state":   {func() { f.idGroups = []string{"builders"} }, "other", http.StatusBadRequest, "expired"},
		"not in group":  {func() { f.idGroups, f.infoGroups = []string{"others"}, nil }, "", http.StatusForbidden, "not in the group builders"},
		"wrong nonce":   {func() { f.idGroups, f.badNonce = []string{"builders"}, true }, "", http.StatusUnauthorized, "expired"},
		"userinfo only": {func() { f.idGroups, f.infoGroups, f.badNonce = nil, []string{"builders"}, false }, "", http.StatusSeeOther, ""},
	} {
		f.badNonce = false
		c.setup()
		resp, body := oidcLogin(t, client, address, f, c.state)
		if resp.StatusCode != c.status || !strings.Contains(body, c.text) {
			t.Errorf("%s: %d\n%s", name, resp.StatusCode, body)
		}
		if c.status != http.StatusSeeOther && cookieNamed(resp, sessionCookie) != nil {
			t.Errorf("%s: a failed login started a session", name)
		}
	}
	if resp, body := browse(t, client, http.MethodGet, address+"/auth/callback?code=code&state=x", nil, nil); resp.StatusCode != http.StatusBadRequest || !strings.Contains(body, "expired") {
		t.Errorf("callback without state cookie: %d", resp.StatusCode)
	}
}

func TestOIDCIssuerDown(t *testing.T) {
	f := newFakeIssuer(t)
	f.Close() // the daemon starts anyway: the configuration of the issuer is read at the first login
	address, roots, _ := startOIDC(t, f.URL)
	if resp, body := browse(t, browser(roots), http.MethodGet, address+"/auth/login", nil, nil); resp.StatusCode != http.StatusBadGateway || !strings.Contains(body, "cannot be reached") {
		t.Fatalf("%d\n%s", resp.StatusCode, body)
	}
}
