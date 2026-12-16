package service

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// fake replaces run, records the commands and fails commands that start with a prefix in fail
func fake(t *testing.T, fail ...string) *[]string {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", "")
	var calls []string
	original := run
	run = func(name string, args ...string) ([]byte, error) {
		call := strings.Join(append([]string{name}, args...), " ")
		calls = append(calls, call)
		for _, prefix := range fail {
			if strings.HasPrefix(call, prefix) {
				return []byte("failed"), errors.New("exit status 1")
			}
		}
		if name == "launchctl" && args[0] == "print" {
			return []byte("gui/501/x = {\n\tstate = running\n}\n"), nil
		}
		return []byte("active\n"), nil
	}
	t.Cleanup(func() { run = original })
	return &calls
}

var options = Options{Binary: "/opt/mono build/monobuild", ConfigPath: "/cfg/a&b.yaml", Path: "/usr/bin:/a%b"}

func TestRenderPlist(t *testing.T) {
	content, err := renderPlist(options, "/logs/daemon.log")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"<string>/opt/mono build/monobuild</string>", "<string>daemon</string>", "<string>/cfg/a&amp;b.yaml</string>", "<string>/usr/bin:/a%b</string>"} {
		if !strings.Contains(string(content), want) {
			t.Errorf("plist misses %s", want)
		}
	}
	if _, err := exec.LookPath("plutil"); err == nil {
		path := filepath.Join(t.TempDir(), "x.plist")
		_ = os.WriteFile(path, content, 0o644)
		if out, err := exec.Command("plutil", "-lint", path).CombinedOutput(); err != nil {
			t.Fatalf("plutil: %s", out)
		}
	}
}

func TestRenderUnit(t *testing.T) {
	o := options
	o.Binary = "/opt/$x/monobuild"
	content, err := renderUnit(o)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`ExecStart="/opt/$$x/monobuild" "daemon" "--daemon-config" "/cfg/a&b.yaml"`, `Environment="PATH=/usr/bin:/a%%b"`} {
		if !strings.Contains(string(content), want) {
			t.Errorf("unit misses %s:\n%s", want, content)
		}
	}
}

func TestLaunchd(t *testing.T) {
	calls := fake(t)
	if status, _ := statusLaunchd(); status != "not installed" {
		t.Fatalf("status %q", status)
	}
	plist, err := installLaunchd(options)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(plist); err != nil {
		t.Fatal(err)
	}
	if status, _ := statusLaunchd(); status != "installed, running" {
		t.Fatalf("status %q", status)
	}
	if err := uninstallLaunchd(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(plist); !os.IsNotExist(err) {
		t.Fatal("plist not removed")
	}
	if err := uninstallLaunchd(); !errors.Is(err, ErrNotInstalled) {
		t.Fatalf("got %v", err)
	}
	want := []string{"launchctl bootout", "launchctl bootstrap", "launchctl print", "launchctl bootout"}
	if len(*calls) != len(want) {
		t.Fatalf("calls %v", *calls)
	}
	for i, prefix := range want {
		if !strings.HasPrefix((*calls)[i], prefix) {
			t.Fatalf("calls %v", *calls)
		}
	}
}

func TestLaunchdBootstrapFails(t *testing.T) {
	fake(t, "launchctl bootstrap")
	if _, err := installLaunchd(options); err == nil || !strings.Contains(err.Error(), "failed") {
		t.Fatalf("got %v", err)
	}
}

func TestSystemd(t *testing.T) {
	calls := fake(t)
	unit, err := installSystemd(options)
	if err != nil {
		t.Fatal(err)
	}
	if status, _ := statusSystemd(); status != "installed, active" {
		t.Fatalf("status %q", status)
	}
	if err := uninstallSystemd(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(unit); !os.IsNotExist(err) {
		t.Fatal("unit not removed")
	}
	want := "systemctl --user daemon-reload|systemctl --user enable monobuild.service|systemctl --user restart monobuild.service|" +
		"systemctl --user is-active monobuild.service|systemctl --user disable --now monobuild.service|systemctl --user daemon-reload"
	if got := strings.Join(*calls, "|"); got != want {
		t.Fatalf("calls %s", got)
	}
}

func TestSystemdFails(t *testing.T) {
	fake(t, "systemctl --user enable")
	if _, err := installSystemd(options); err == nil || !strings.Contains(err.Error(), "enable") {
		t.Fatalf("got %v", err)
	}
}
