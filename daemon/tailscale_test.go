package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"tailscale.com/client/tailscale/apitype"
	"tailscale.com/ipn/ipnstate"
	"tailscale.com/tailcfg"
	"tailscale.com/types/views"
)

func loadWebConfig(t *testing.T, yaml string) (Config, error) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "daemon.json")
	if err := os.WriteFile(path, []byte(yaml), 0o600); err != nil {
		t.Fatal(err)
	}
	return LoadConfig(path)
}

func TestTailscaleConfig(t *testing.T) {
	for yaml, want := range map[string]string{
		`{"web": {"tailscale": {"enabled": true}}}`:                                   "hostname must be set",
		`{"web": {"tailscale": {"enabled": true, "hostname": "a b"}}}`:                "only letters",
		`{"web": {"tailscale": {"enabled": true, "hostname": "mb", "auth": "x"}}}`:    "auth must be owner or oidc",
		`{"web": {"tailscale": {"enabled": true, "hostname": "mb", "auth": "oidc"}}}`: "needs web.oidc",
		`{"web": {"oidc": {"issuer": "https://id.example", "clientID": "c"}}}`:        "web.oidc is not used",
	} {
		if _, err := loadWebConfig(t, yaml); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: got %v, want %q", yaml, err, want)
		}
	}
	cfg, err := loadWebConfig(t, `{"web": {"tailscale": {"hostname": "ignored"}}}`) // not enabled: nothing is checked or used
	if err != nil || cfg.Web.Tailscale.Enabled {
		t.Fatalf("%+v, %v", cfg.Web.Tailscale, err)
	}
	cfg, err = loadWebConfig(t, `{"web": {"tailscale": {"enabled": true, "hostname": "build-box"}}}`)
	if err != nil || cfg.Web.Tailscale.Auth != TailscaleAuthOwner || filepath.Base(cfg.Web.Tailscale.Dir) != "tailscale" {
		t.Fatalf("defaults %+v, %v", cfg.Web.Tailscale, err)
	}
}

func TestOIDCConfig(t *testing.T) {
	// withRemote returns a configuration with a remote listener and the given web part
	withRemote := func(web string) string {
		return `{"remote": {"listen": ":7780", "tlsCert": "c", "tlsKey": "k", "tokens": [{"name": "a", "sha256": "` + strings.Repeat("0", 64) + `"}]}, "web": ` + web + `}`
	}
	for yaml, want := range map[string]string{
		withRemote(`{"oidc": {"issuer": "http://id.example", "clientID": "c", "redirectURL": "https://h/auth/callback"}}`): "must use https",
		withRemote(`{"oidc": {"issuer": "https://id.example", "redirectURL": "https://h/auth/callback"}}`):                 "clientID",
		withRemote(`{"oidc": {"issuer": "https://id.example", "clientID": "c"}}`):                                          "redirectURL",
		withRemote(`{"oidc": {"issuer": "https://id.example", "clientID": "c", "redirectURL": "http://h/auth/callback"}}`): "redirectURL",
	} {
		if _, err := loadWebConfig(t, yaml); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: got %v, want %q", yaml, err, want)
		}
	}
	cfg, err := loadWebConfig(t, withRemote(`{"oidc": {"issuer": "https://id.example", "clientID": "c", "redirectURL": "https://h/auth/callback"}}`))
	if err != nil || *cfg.Web.OIDC.Group != "monobuild" || len(cfg.Web.OIDC.Scopes) != 4 {
		t.Fatalf("defaults %+v, %v", cfg.Web.OIDC, err)
	}
	cfg, err = loadWebConfig(t, withRemote(`{"oidc": {"issuer": "https://id.example", "clientID": "c", "redirectURL": "https://h/auth/callback", "group": ""}}`))
	if err != nil || *cfg.Web.OIDC.Group != "" {
		t.Fatalf("an empty group must stay empty: %v", err)
	}
	// on the tailnet only: no redirectURL needed, it comes from the DNS name of the node
	if _, err := loadWebConfig(t, `{"web": {"oidc": {"issuer": "https://id.example", "clientID": "c"}, "tailscale": {"enabled": true, "hostname": "mb", "auth": "oidc"}}}`); err != nil {
		t.Fatal(err)
	}
}

func TestTailscaleOwner(t *testing.T) {
	status := func(tags []string, user tailcfg.UserID, users map[tailcfg.UserID]tailcfg.UserProfile) *ipnstate.Status {
		self := &ipnstate.PeerStatus{UserID: user}
		if tags != nil {
			v := views.SliceOf(tags)
			self.Tags = &v
		}
		return &ipnstate.Status{Self: self, User: users}
	}
	users := map[tailcfg.UserID]tailcfg.UserProfile{7: {ID: 7, LoginName: "alice@example.com"}}
	if id, login, err := owner(status(nil, 7, users)); err != nil || id != 7 || login != "alice@example.com" {
		t.Fatalf("%d %s %v", id, login, err)
	}
	if _, _, err := owner(status([]string{"tag:ci"}, 7, users)); err == nil || !strings.Contains(err.Error(), "tagged") {
		t.Fatalf("tagged node: %v", err)
	}
	if _, _, err := owner(status(nil, 8, users)); err == nil {
		t.Fatal("unknown owner accepted")
	}
	if _, _, err := owner(&ipnstate.Status{}); err == nil {
		t.Fatal("no status accepted")
	}
}

func TestTailscaleProtect(t *testing.T) {
	s := New(Config{}, "test")
	for name, c := range map[string]struct {
		who  *apitype.WhoIsResponse
		err  error
		want int
	}{
		"owner":      {&apitype.WhoIsResponse{UserProfile: &tailcfg.UserProfile{ID: 7}}, nil, http.StatusOK},
		"other user": {&apitype.WhoIsResponse{UserProfile: &tailcfg.UserProfile{ID: 8, LoginName: "bob"}}, nil, http.StatusForbidden},
		"no profile": {&apitype.WhoIsResponse{}, nil, http.StatusForbidden},
		"whois fail": {nil, errors.New("no peer"), http.StatusForbidden},
	} {
		auth := &tailscaleOwner{owner: 7, whoIs: func(context.Context, string) (*apitype.WhoIsResponse, error) { return c.who, c.err }}
		rec := httptest.NewRecorder()
		auth.protect(s, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {})).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
		if rec.Code != c.want {
			t.Errorf("%s: %d, want %d", name, rec.Code, c.want)
		}
	}
}

func TestTailscaleLog(t *testing.T) {
	var buf bytes.Buffer
	logf := tailscaleLog(slog.New(slog.NewJSONHandler(&buf, nil)))
	logf("To start this tsnet server, restart with TS_AUTHKEY set, or go to: %s", "https://login.example/a/123")
	logf("tsnet running state path %s", "/state")
	var entries []struct{ Level, Msg string }
	for line := range strings.Lines(buf.String()) {
		var e struct{ Level, Msg string }
		if err := json.Unmarshal([]byte(line), &e); err != nil {
			t.Fatal(err)
		}
		entries = append(entries, e)
	}
	if len(entries) != 2 {
		t.Fatalf("%d entries", len(entries))
	}
	if entries[0].Level != "WARN" || !strings.Contains(entries[0].Msg, "https://login.example/a/123") || !strings.Contains(entries[0].Msg, "authKeyFile") {
		t.Errorf("login URL: %+v", entries[0])
	}
	if entries[1].Level != "INFO" || entries[1].Msg != "tailscale: tsnet running state path /state" {
		t.Errorf("other message: %+v", entries[1])
	}
}
