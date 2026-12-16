package daemon

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/monobuild/monobuild/api"
)

// startWeb runs a daemon with the web UI on a free loopback port and returns the UI address
func startWeb(t *testing.T) (*testDaemon, string) {
	t.Helper()
	d := startDaemon(t, func(cfg *Config) { cfg.Web.Listen = "127.0.0.1:0" })
	info, err := api.NewClient(d.socket).Info(context.Background())
	if err != nil || !strings.HasPrefix(info.WebURL, "http://127.0.0.1:") {
		t.Fatalf("info %+v, %v", info, err)
	}
	return d, info.WebURL
}

func webGet(t *testing.T, url, host string) *http.Response {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	if host != "" {
		req.Host = host
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = resp.Body.Close() })
	return resp
}

func TestWebServesPages(t *testing.T) {
	_, url := startWeb(t)
	resp := webGet(t, url+"/", "")
	if resp.StatusCode != http.StatusOK || !strings.Contains(resp.Header.Get("Content-Security-Policy"), "default-src 'self'") {
		t.Fatalf("got %d %v", resp.StatusCode, resp.Header)
	}
	if resp := webGet(t, url+"/static/style.css", ""); resp.StatusCode != http.StatusOK || !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/css") {
		t.Fatalf("static: %d %s", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
}

func TestWebRefusesForeignHost(t *testing.T) {
	_, url := startWeb(t)
	if resp := webGet(t, url+"/", "attacker.example"); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("got %d", resp.StatusCode)
	}
	if resp := webGet(t, url+"/", "localhost:1"); resp.StatusCode != http.StatusOK {
		t.Fatalf("localhost: got %d", resp.StatusCode)
	}
}

func TestWebHasNoJSONAPI(t *testing.T) {
	_, url := startWeb(t)
	if resp := webGet(t, url+"/v1/builds", ""); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("got %d", resp.StatusCode)
	}
}

func TestIsLoopback(t *testing.T) {
	for host, want := range map[string]bool{"localhost": true, "127.0.0.1": true, "::1": true, "0.0.0.0": false, "": false, "example.com": false, "192.168.1.2": false} {
		if got := isLoopback(host); got != want {
			t.Errorf("isLoopback(%q) = %v", host, got)
		}
	}
}
