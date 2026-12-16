package daemon

import (
	"crypto/tls"
	"crypto/x509"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

// browser is an HTTPS client that does not follow redirects
func browser(roots *x509.CertPool) *http.Client {
	return &http.Client{
		Transport:     &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots}},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

func browse(t *testing.T, client *http.Client, method, address string, form url.Values, header map[string]string) (*http.Response, string) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), method, address, strings.NewReader(form.Encode()))
	if err != nil {
		t.Fatal(err)
	}
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	for k, v := range header {
		req.Header.Set(k, v)
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	return resp, string(body)
}

func sessionOf(t *testing.T, resp *http.Response) *http.Cookie {
	t.Helper()
	for _, c := range resp.Cookies() {
		if c.Name == sessionCookie {
			return c
		}
	}
	t.Fatalf("no session cookie in %v", resp.Header)
	return nil
}

func TestWebLogin(t *testing.T) {
	_, address, roots, token := startRemote(t)
	client := browser(roots)

	if resp, _ := browse(t, client, http.MethodGet, address+"/", nil, nil); resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/login" {
		t.Fatalf("without session: %d %s", resp.StatusCode, resp.Header.Get("Location"))
	}
	if resp, _ := browse(t, client, http.MethodGet, address+"/static/style.css", nil, nil); resp.StatusCode != http.StatusOK {
		t.Fatalf("static files need no session: %d", resp.StatusCode)
	}
	if resp, body := browse(t, client, http.MethodPost, address+"/login", url.Values{"token": {"mbt_wrong"}}, nil); resp.StatusCode != http.StatusUnauthorized || !strings.Contains(body, "not valid") {
		t.Fatalf("wrong token: %d", resp.StatusCode)
	}

	resp, _ := browse(t, client, http.MethodPost, address+"/login", url.Values{"token": {token}}, nil)
	cookie := sessionOf(t, resp)
	if resp.StatusCode != http.StatusSeeOther || !cookie.Secure || !cookie.HttpOnly || cookie.SameSite != http.SameSiteStrictMode || cookie.MaxAge != 12*3600 {
		t.Fatalf("login: %d, cookie %+v", resp.StatusCode, cookie)
	}
	withCookie := map[string]string{"Cookie": cookie.Name + "=" + cookie.Value}
	if resp, body := browse(t, client, http.MethodGet, address+"/", nil, withCookie); resp.StatusCode != http.StatusOK || !strings.Contains(body, "signed in as laptop") {
		t.Fatalf("with session: %d", resp.StatusCode)
	}
	if resp, _ := browse(t, client, http.MethodGet, address+"/v1/daemon", nil, withCookie); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("the API must need the bearer token, not the cookie: %d", resp.StatusCode)
	}

	resp, _ = browse(t, client, http.MethodPost, address+"/logout", url.Values{}, withCookie)
	if resp.StatusCode != http.StatusSeeOther || sessionOf(t, resp).MaxAge >= 0 {
		t.Fatalf("logout: %d", resp.StatusCode)
	}
	if resp, _ := browse(t, client, http.MethodGet, address+"/", nil, withCookie); resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("the session must end at logout: %d", resp.StatusCode)
	}
}

func TestWebLoginCrossOrigin(t *testing.T) {
	_, address, roots, token := startRemote(t)
	resp, _ := browse(t, browser(roots), http.MethodPost, address+"/login", url.Values{"token": {token}}, map[string]string{"Sec-Fetch-Site": "cross-site"})
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("cross-site login: got %d", resp.StatusCode)
	}
}

func TestWebPollAfterSessionEnd(t *testing.T) {
	_, address, roots, _ := startRemote(t)
	resp, _ := browse(t, browser(roots), http.MethodGet, address+"/fragments/running", nil, map[string]string{"HX-Request": "true"})
	if resp.StatusCode != http.StatusUnauthorized || resp.Header.Get("HX-Redirect") != "/login" {
		t.Fatalf("got %d %v", resp.StatusCode, resp.Header)
	}
}

func TestSessionExpires(t *testing.T) {
	ss := newSessions()
	id := ss.create("a")
	if name, ok := ss.lookup(id); !ok || name != "a" {
		t.Fatal("new session not found")
	}
	ss.items[id] = session{name: "a", expires: time.Now().Add(-time.Second)}
	if _, ok := ss.lookup(id); ok {
		t.Fatal("expired session accepted")
	}
	if len(ss.items) != 0 {
		t.Fatal("expired session not removed")
	}
}
