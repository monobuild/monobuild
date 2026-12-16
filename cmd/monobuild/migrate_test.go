package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/monobuild/monobuild/daemon"
)

func TestMigrateDaemonConfig(t *testing.T) {
	dir := t.TempDir()
	source := filepath.Join(dir, "daemon.yaml")
	yamlConfig := "maxBuilds: 2\ntimeout: 30m\nlogLevel: warn\nallowedRoots: [\"~/src\"]\nweb:\n  listen: 127.0.0.1:7781\n  oidc:\n    issuer: https://id.example\n    clientID: c\n    group: \"\"\n  tailscale:\n    enabled: on\n    hostname: mb\n    auth: oidc\n"
	if err := os.WriteFile(source, []byte(yamlConfig), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := MigrateDaemonConfig(source); err != nil {
		t.Fatal(err)
	}
	cfg, err := daemon.LoadConfig(filepath.Join(dir, "daemon.json"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.MaxBuilds != 2 || cfg.Timeout != 30*time.Minute || cfg.LogLevel.String() != "WARN" || cfg.Web.Listen != "127.0.0.1:7781" ||
		cfg.Web.OIDC == nil || cfg.Web.OIDC.Group == nil || *cfg.Web.OIDC.Group != "" || !cfg.Web.Tailscale.Enabled {
		t.Fatalf("got %+v", cfg)
	}
	if err := MigrateDaemonConfig(source); err == nil {
		t.Error("an existing daemon.json was overwritten")
	}
	if err := MigrateDaemonConfig(filepath.Join(dir, "daemon.json")); err == nil {
		t.Error("a JSON file was taken as YAML")
	}
}
