package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/monobuild/monobuild/api"
	"github.com/monobuild/monobuild/daemon"
)

// startTestDaemon runs a daemon on a socket with the workspace as its allowed root and returns the socket and a client
func startTestDaemon(t *testing.T, workspace string, labels ...string) (string, *api.Client) {
	t.Helper()
	tmp, err := os.MkdirTemp("", "mbd") // short: macOS limits socket paths
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(tmp) })
	cfg := daemon.Config{
		Socket: filepath.Join(tmp, "d.sock"), MaxBuilds: 1, MaxOutputBytes: 1 << 20, AllowedRoots: []string{workspace},
		Labels:    labels,
		Mise:      daemon.MiseConfig{Disabled: true},
		History:   daemon.HistoryConfig{Days: 1, Directory: filepath.Join(tmp, "history")},
		Uploads:   daemon.UploadsConfig{Days: 1, Directory: filepath.Join(tmp, "uploads")},
		Artifacts: daemon.ArtifactsConfig{MaxBytes: 1 << 20},
	}
	ctx, cancel := context.WithCancel(context.Background())
	served := make(chan error, 1)
	go func() { served <- daemon.New(cfg, "test").Serve(ctx) }()
	t.Cleanup(func() { cancel(); <-served })
	client := api.NewClient(cfg.Socket)
	for _, err := client.Info(ctx); err != nil; _, err = client.Info(ctx) {
		time.Sleep(10 * time.Millisecond)
	}
	return cfg.Socket, client
}

func TestGetArtifacts(t *testing.T) {
	workspace := t.TempDir()
	socket, client := startTestDaemon(t, workspace)
	ctx := context.Background()

	marker := `{"label": "a", "artifacts": ["out/*.txt"], "commands": ["mkdir -p out", "echo result > out/r.txt"]}`
	if err := os.WriteFile(filepath.Join(workspace, ".MONOBUILD"), []byte(marker), 0o644); err != nil {
		t.Fatal(err)
	}
	request := api.BuildRequest{Workspace: api.Workspace{Type: api.WorkspaceLocalPath, Path: workspace}}
	build, err := client.Create(ctx, request)
	if err != nil {
		t.Fatal(err)
	}
	if err := client.Events(ctx, build.ID, func(api.Event) error { return nil }); err != nil { // returns at the end of the build
		t.Fatal(err)
	}

	o := Options{DaemonAddress: socket}
	out := t.TempDir()
	if err := GetArtifacts(o, build.ID, out, false); err != nil {
		t.Fatal(err)
	}
	if content, err := os.ReadFile(filepath.Join(out, "out", "r.txt")); err != nil || string(content) != "result\n" {
		t.Fatalf("got %q, %v", content, err)
	}
	if err := GetArtifacts(o, build.ID, out, false); err == nil || !strings.Contains(err.Error(), "--force") {
		t.Fatalf("an existing file must not be overwritten: %v", err)
	}
	if err := GetArtifacts(o, build.ID, out, true); err != nil {
		t.Fatal(err)
	}
}
