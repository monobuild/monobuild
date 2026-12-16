package daemon

import (
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func writeConfig(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "daemon.yaml")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestLoadConfig(t *testing.T) {
	home, _ := os.UserHomeDir()
	cfg, err := LoadConfig(writeConfig(t, "maxBuilds: 3\ntimeout: 10m\nlogLevel: warn\nallowedRoots: [\"~/src\"]\nsocket: ~/d.sock\nmise:\n  disabled: true\n"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.MaxBuilds != 3 || cfg.Timeout != 10*time.Minute || !cfg.Mise.Disabled || cfg.LogLevel != slog.LevelWarn {
		t.Fatalf("got %+v", cfg)
	}
	if cfg.AllowedRoots[0] != filepath.Join(home, "src") || cfg.Socket != filepath.Join(home, "d.sock") {
		t.Fatalf("~/ not expanded: %+v", cfg)
	}
}

func TestLoadConfigDefaults(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", "/run/user/1")
	home, _ := os.UserHomeDir()
	cfg, err := LoadConfig(writeConfig(t, ""))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.MaxBuilds != 1 || cfg.LogLevel != slog.LevelInfo || cfg.Socket != "/run/user/1/monobuild.sock" || len(cfg.AllowedRoots) != 1 || cfg.AllowedRoots[0] != home {
		t.Fatalf("got %+v", cfg)
	}
}

func TestLoadConfigErrors(t *testing.T) {
	for name, path := range map[string]string{
		"unknown key":   writeConfig(t, "maxbuild: 3\n"),
		"negative":      writeConfig(t, "maxBuilds: -1\n"),
		"relative root": writeConfig(t, "allowedRoots: [src]\n"),
		"log level":     writeConfig(t, "logLevel: trace\n"),
		"missing file":  filepath.Join(t.TempDir(), "missing.yaml"),
	} {
		if _, err := LoadConfig(path); err == nil {
			t.Errorf("%s: expected error", name)
		}
	}
}

func TestLoadConfigHistoryDefaults(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", "/state")
	cfg, err := LoadConfig(writeConfig(t, ""))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.History.Days != 7 || cfg.History.Directory != "/state/monobuild/history" || cfg.History.Disabled {
		t.Fatalf("got %+v", cfg.History)
	}
}

func TestLoadConfigWebListen(t *testing.T) {
	if _, err := LoadConfig(writeConfig(t, "web:\n  listen: \"7781\"\n")); err == nil {
		t.Fatal("expected error for an address without host")
	}
	for _, address := range []string{":7781", "0.0.0.0:7781", "192.168.1.2:7781"} {
		if _, err := LoadConfig(writeConfig(t, "web:\n  listen: \""+address+"\"\n")); err == nil {
			t.Errorf("%s: only localhost addresses are allowed", address)
		}
	}
	cfg, err := LoadConfig(writeConfig(t, "web:\n  listen: 127.0.0.1:7781\n"))
	if err != nil || cfg.Web.Listen != "127.0.0.1:7781" {
		t.Fatalf("got %+v, %v", cfg.Web, err)
	}
}
