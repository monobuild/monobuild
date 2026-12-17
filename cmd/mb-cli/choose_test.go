package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/monobuild/monobuild/api"
)

// writeClientConfig writes a client configuration with the sockets and returns its path
func writeClientConfig(t *testing.T, sockets ...string) string {
	t.Helper()
	var entries []string
	for _, s := range sockets {
		entries = append(entries, `{"address": "`+s+`"}`)
	}
	path := filepath.Join(t.TempDir(), "client.json")
	if err := os.WriteFile(path, []byte(`{"daemons": [`+strings.Join(entries, ", ")+`]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestChoose(t *testing.T) {
	workspace := t.TempDir()
	plain, plainClient := startTestDaemon(t, workspace)
	xcode, _ := startTestDaemon(t, workspace, "xcode")
	missing := filepath.Join(t.TempDir(), "none.sock")
	writeFiles(t, map[string]string{filepath.Join(workspace, ".MONOBUILD"): `{"label": "ios", "requires": ["xcode"]}`})

	o := Options{Marker: ".MONOBUILD", ClientConfig: writeClientConfig(t, missing, plain, xcode)}
	d, err := choose(workspace, o)
	if err != nil || d.address != xcode {
		t.Fatalf("the daemon with the label: got %q, %v", d.address, err)
	}

	o.ClientConfig = writeClientConfig(t, missing, plain)
	if _, err := choose(workspace, o); err == nil || !strings.Contains(err.Error(), "no daemon can run the build") ||
		!strings.Contains(err.Error(), "-skip-unmet") || !strings.Contains(err.Error(), "none.sock") {
		t.Fatalf("no daemon has the label: %v", err)
	}
	o.SkipUnmet = true
	o.ClientConfig = writeClientConfig(t, plain, xcode)
	if d, err := choose(workspace, o); err != nil || d.address != xcode {
		t.Fatalf("skip unmet prefers the daemon that runs more: got %q, %v", d.address, err)
	}

	// a running build makes the first daemon busy, so the second one with a free slot wins
	busy := t.TempDir()
	writeFiles(t, map[string]string{filepath.Join(busy, ".MONOBUILD"): `{"label": "wait", "commands": ["sleep 30"]}`})
	plain, plainClient = startTestDaemon(t, busy)
	other, _ := startTestDaemon(t, busy)
	build, err := plainClient.Create(context.Background(), api.BuildRequest{Workspace: api.Workspace{Type: api.WorkspaceLocalPath, Path: busy}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = plainClient.Cancel(context.Background(), build.ID) })
	for info, _ := plainClient.Info(context.Background()); info.Running == 0; info, _ = plainClient.Info(context.Background()) {
		time.Sleep(10 * time.Millisecond)
	}
	o = Options{Marker: ".MONOBUILD", ClientConfig: writeClientConfig(t, plain, other)}
	if d, err := choose(busy, o); err != nil || d.address != other {
		t.Fatalf("the daemon with a free slot: got %q, %v", d.address, err)
	}
	if d, err := choose(busy, Options{Marker: ".MONOBUILD", ClientConfig: o.ClientConfig, DaemonAddress: plain}); err != nil || d.address != plain {
		t.Fatalf("--daemon-address wins over the client configuration: got %q, %v", d.address, err)
	}
}

func TestLoadClientConfig(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	for _, test := range []struct{ content, want string }{
		{`{"daemons": [{"address": "https://b:7780", "tokenFile": "~/t"}]}`, ""},
		{`{"daemons": [{"address": "https://b:7780"}]}`, "needs tokenFile"},
		{`{"daemon": []}`, "unknown"},
	} {
		path := filepath.Join(dir, "client.json")
		if err := os.WriteFile(path, []byte(test.content), 0o600); err != nil {
			t.Fatal(err)
		}
		cfg, err := loadClientConfig(path)
		switch {
		case test.want == "" && err != nil:
			t.Errorf("%s: %v", test.content, err)
		case test.want == "" && cfg.Daemons[0].TokenFile != filepath.Join(home, "t"):
			t.Errorf("%s: ~ not expanded: %q", test.content, cfg.Daemons[0].TokenFile)
		case test.want != "" && (err == nil || !strings.Contains(err.Error(), test.want)):
			t.Errorf("%s: want error with %q, got %v", test.content, test.want, err)
		}
	}
	if _, err := loadClientConfig(filepath.Join(dir, "missing.json")); err == nil {
		t.Error("a given file must exist")
	}
}

func TestGetArtifactsFromSecondDaemon(t *testing.T) {
	workspace := t.TempDir()
	first, _ := startTestDaemon(t, workspace)
	second, client := startTestDaemon(t, workspace)
	writeFiles(t, map[string]string{filepath.Join(workspace, ".MONOBUILD"): `{"label": "a", "artifacts": ["r.txt"], "commands": ["echo r > r.txt"]}`})
	ctx := context.Background()
	build, err := client.Create(ctx, api.BuildRequest{Workspace: api.Workspace{Type: api.WorkspaceLocalPath, Path: workspace}})
	if err != nil {
		t.Fatal(err)
	}
	if err := client.Events(ctx, build.ID, func(api.Event) error { return nil }); err != nil {
		t.Fatal(err)
	}
	out := t.TempDir()
	missing := filepath.Join(t.TempDir(), "none.sock") // a daemon that does not answer is left out
	if err := GetArtifacts(Options{ClientConfig: writeClientConfig(t, missing, first, second)}, build.ID, out, false); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(out, "r.txt")); err != nil {
		t.Fatal(err)
	}
	err = GetArtifacts(Options{ClientConfig: writeClientConfig(t, missing, first)}, build.ID, out, true)
	if err == nil || !strings.Contains(err.Error(), "no daemon has build") || !strings.Contains(err.Error(), "none.sock") {
		t.Fatalf("got %v", err)
	}
}
