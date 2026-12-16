package daemon

import (
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func writeConfig(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "daemon.json")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestLoadConfig(t *testing.T) {
	home, _ := os.UserHomeDir()
	cfg, err := LoadConfig(writeConfig(t, `{"maxBuilds": 3, "timeout": "10m", "logLevel": "warn", "allowedRoots": ["~/src"], "socket": "~/d.sock", "mise": {"disabled": true}}`))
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
		"negative":      writeConfig(t, `{"maxBuilds": -1}`),
		"relative root": writeConfig(t, `{"allowedRoots": ["src"]}`),
		"log level":     writeConfig(t, `{"logLevel": "trace"}`),
		"missing file":  filepath.Join(t.TempDir(), "missing.json"),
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
	if _, err := LoadConfig(writeConfig(t, `{"web": {"listen": "7781"}}`)); err == nil {
		t.Fatal("expected error for an address without host")
	}
	for _, address := range []string{":7781", "0.0.0.0:7781", "192.168.1.2:7781"} {
		if _, err := LoadConfig(writeConfig(t, "web:\n  listen: \""+address+"\"\n")); err == nil {
			t.Errorf("%s: only localhost addresses are allowed", address)
		}
	}
	cfg, err := LoadConfig(writeConfig(t, `{"web": {"listen": "127.0.0.1:7781"}}`))
	if err != nil || cfg.Web.Listen != "127.0.0.1:7781" {
		t.Fatalf("got %+v, %v", cfg.Web, err)
	}
}

func TestLoadConfigYAML(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	path, err := DefaultConfigPath()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := LoadConfig(""); err != nil {
		t.Fatalf("no file at all: %v", err)
	}
	old := strings.TrimSuffix(path, ".json") + ".yaml"
	if err := os.MkdirAll(filepath.Dir(old), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(old, []byte("maxBuilds: 2\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadConfig(""); err == nil || !strings.Contains(err.Error(), "monobuild daemon migrate") {
		t.Errorf("only daemon.yaml: got %v", err)
	}
	if _, err := LoadConfig(old); err == nil || !strings.Contains(err.Error(), "monobuild daemon migrate") {
		t.Errorf("explicit daemon.yaml: got %v", err)
	}
	if err := os.WriteFile(path, []byte(`{"maxBuilds": 2}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if cfg, err := LoadConfig(""); err != nil || cfg.MaxBuilds != 2 {
		t.Errorf("daemon.json next to daemon.yaml: %+v, %v", cfg, err)
	}
	if _, err := LoadConfig(writeConfig(t, `{"timeout": 30}`)); err == nil {
		t.Error("a timeout without a unit was accepted")
	}
}
