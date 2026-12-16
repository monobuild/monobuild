package daemon

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/monobuild/monobuild/api"
)

// startRoles starts a daemon with one remote client per role and returns a client for each, by name
func startRoles(t *testing.T) (*testDaemon, map[string]*Client) {
	t.Helper()
	certFile, keyFile, roots := selfSigned(t, t.TempDir())
	tokens := map[string]string{}
	var configs []TokenConfig
	for _, name := range []string{"reader", "builder", "other-builder", "admin"} {
		token, hash := NewToken()
		tokens[name] = token
		role := map[string]string{"reader": RoleRead, "admin": RoleAdmin}[name] // the builders use the default
		configs = append(configs, TokenConfig{Name: name, Role: role, SHA256: hash})
	}
	d := startDaemon(t, func(cfg *Config) {
		cfg.Remote = RemoteConfig{Listen: "127.0.0.1:0", TLSCert: certFile, TLSKey: keyFile, Tokens: configs}
	})
	info, err := api.NewClient(d.socket).Info(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	clients := map[string]*Client{}
	for name, token := range tokens {
		if clients[name], err = api.NewRemoteClient(info.RemoteURL, token, roots); err != nil {
			t.Fatal(err)
		}
	}
	return d, clients
}

// createUpload starts an upload build of dir without waiting for it
func createUpload(t *testing.T, client *Client, dir string) (Build, error) {
	t.Helper()
	files, _, err := api.Manifest(dir, "")
	if err != nil {
		t.Fatal(err)
	}
	request := BuildRequest{Workspace: Workspace{Type: WorkspaceUpload, Path: dir, Files: files}}
	build, err := client.Create(t.Context(), request)
	if problem, ok := errors.AsType[*Problem](err); ok && problem.Code == "BLOBS_MISSING" {
		if err := client.Upload(request.Workspace, dir, problem.Missing, io.Discard); err != nil {
			return build, err
		}
		build, err = client.Create(t.Context(), request)
	}
	return build, err
}

func forbidden(err error) bool {
	problem, ok := errors.AsType[*Problem](err)
	return ok && problem.Code == "FORBIDDEN"
}

func TestRoles(t *testing.T) {
	d, clients := startRoles(t)
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{".MONOBUILD": `{"label": "a", "commands": ["sleep 30"]}`})

	if _, err := createUpload(t, clients["reader"], dir); !forbidden(err) {
		t.Fatalf("reader created a build or uploaded: %v", err)
	}
	if err := clients["reader"].PutFile(hashOf("x"), writeSecrets(t, "x", 0o600)); !forbidden(err) {
		t.Fatalf("reader uploaded: %v", err)
	}

	own, err := createUpload(t, clients["builder"], dir)
	if err != nil {
		t.Fatal(err)
	}
	if own.Client != "builder" {
		t.Fatalf("client %q", own.Client)
	}
	foreign, err := createUpload(t, clients["other-builder"], dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := clients["reader"].Info(t.Context()); err != nil {
		t.Fatalf("reader cannot read: %v", err)
	}
	for name, id := range map[string]string{"reader": own.ID, "builder": foreign.ID} {
		if err := clients[name].Cancel(t.Context(), id); !forbidden(err) {
			t.Fatalf("%s cancelled build %s: %v", name, id, err)
		}
	}
	if err := clients["builder"].Cancel(t.Context(), own.ID); err != nil {
		t.Fatalf("builder cannot cancel its own build: %v", err)
	}
	if err := clients["admin"].Cancel(t.Context(), foreign.ID); err != nil {
		t.Fatalf("admin cannot cancel another build: %v", err)
	}
	if err := api.NewClient(d.socket).Cancel(t.Context(), own.ID); err != nil && !strings.Contains(err.Error(), "BUILD_FINISHED") {
		t.Fatalf("the socket must be able to cancel any build: %v", err)
	}
}

func TestRemoteConfigRole(t *testing.T) {
	_, hash := NewToken()
	r := RemoteConfig{Listen: ":1", TLSCert: "c", TLSKey: "k", Tokens: []TokenConfig{{Name: "a", SHA256: hash, Role: "owner"}}}
	if err := r.check(); err == nil {
		t.Fatal("unknown role accepted")
	}
}
