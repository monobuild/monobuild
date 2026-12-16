package methods

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/monobuild/monobuild/daemon"
	"github.com/spf13/viper"
)

func TestGetArtifacts(t *testing.T) {
	tmp, err := os.MkdirTemp("", "mbd") // short: macOS limits socket paths
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(tmp) })
	workspace := t.TempDir()
	cfg := daemon.Config{
		Socket: filepath.Join(tmp, "d.sock"), MaxBuilds: 1, MaxOutputBytes: 1 << 20, AllowedRoots: []string{workspace},
		Mise:      daemon.MiseConfig{Disabled: true},
		History:   daemon.HistoryConfig{Days: 1, Directory: filepath.Join(tmp, "history")},
		Uploads:   daemon.UploadsConfig{Days: 1, Directory: filepath.Join(tmp, "uploads")},
		Artifacts: daemon.ArtifactsConfig{MaxBytes: 1 << 20},
	}
	ctx, cancel := context.WithCancel(context.Background())
	served := make(chan error, 1)
	go func() { served <- daemon.New(cfg, "test").Serve(ctx) }()
	t.Cleanup(func() { cancel(); <-served })
	client := daemon.NewClient(cfg.Socket)
	for _, err := client.Info(ctx); err != nil; _, err = client.Info(ctx) {
		time.Sleep(10 * time.Millisecond)
	}

	marker := "label: a\nartifacts: [\"out/*.txt\"]\ncommands: [\"mkdir -p out\", \"echo result > out/r.txt\"]\n"
	if err := os.WriteFile(filepath.Join(workspace, ".MONOBUILD"), []byte(marker), 0o644); err != nil {
		t.Fatal(err)
	}
	request := daemon.BuildRequest{Workspace: daemon.Workspace{Type: daemon.WorkspaceLocalPath, Path: workspace}}
	build, err := client.Create(ctx, request)
	if err != nil {
		t.Fatal(err)
	}
	if err := client.Events(ctx, build.ID, func(daemon.Event) error { return nil }); err != nil { // returns at the end of the build
		t.Fatal(err)
	}

	viper.Set("daemon-address", cfg.Socket)
	t.Cleanup(func() { viper.Set("daemon-address", "") })
	out := t.TempDir()
	if err := GetArtifacts(build.ID, out, false); err != nil {
		t.Fatal(err)
	}
	if content, err := os.ReadFile(filepath.Join(out, "out", "r.txt")); err != nil || string(content) != "result\n" {
		t.Fatalf("got %q, %v", content, err)
	}
	if err := GetArtifacts(build.ID, out, false); err == nil || !strings.Contains(err.Error(), "--force") {
		t.Fatalf("an existing file must not be overwritten: %v", err)
	}
	if err := GetArtifacts(build.ID, out, true); err != nil {
		t.Fatal(err)
	}
}
