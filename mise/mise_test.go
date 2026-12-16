package mise

import (
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/monobuild/monobuild"
)

// fakeMise writes a mise script that logs its arguments and prints MB_MISE=yes for env. With FAKE_MISE_MISSING,
// install --dry-run-code reports a missing tool; install writes a line to stderr and logs NO_COLOR.
const fakeMise = `#!/bin/sh
echo "$*" >> "$FAKE_MISE_LOG"
if [ "$1" = "$FAKE_MISE_FAIL" ]; then echo "failed $1" >&2; exit 1; fi
if [ "$2" = --dry-run-code ]; then [ -n "$FAKE_MISE_MISSING" ] && exit 1; exit 0; fi
if [ "$1" = install ]; then echo "NO_COLOR=$NO_COLOR" >> "$FAKE_MISE_LOG"; echo "installing" >&2; fi
if [ "$1" = env ]; then echo '{"MB_MISE":"yes"}'; fi
`

func newFake(t *testing.T) (*Tools, string) {
	t.Helper()
	dir := t.TempDir()
	binary := filepath.Join(dir, "mise")
	if err := os.WriteFile(binary, []byte(fakeMise), 0o755); err != nil {
		t.Fatal(err)
	}
	tools, err := New(binary)
	if err != nil {
		t.Fatal(err)
	}
	return tools, filepath.Join(dir, "log")
}

func configuration(dir string) *monobuild.BuildConfiguration {
	bc := &monobuild.BuildConfiguration{Label: "a"}
	bc.SetDirectory(dir)
	return bc
}

func TestPrepareOrderAndCache(t *testing.T) {
	tools, log := newFake(t)
	base := []string{"FAKE_MISE_LOG=" + log}
	for range 2 {
		env, err := tools.Prepare(context.Background(), configuration("."), base)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Contains(env, "MB_MISE=yes") {
			t.Fatalf("mise environment missing: %v", env)
		}
	}
	calls, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := string(calls), "env --json\ninstall --dry-run-code\nenv --json\n"; got != want {
		t.Fatalf("got calls %q, want %q (one run per directory, no install when nothing is missing)", got, want)
	}
}

func TestPrepareInstallsMissing(t *testing.T) {
	for _, noColor := range []bool{false, true} {
		tools, log := newFake(t)
		var output strings.Builder
		tools.Output = func(*monobuild.BuildConfiguration) io.Writer { return &output }
		tools.NoColor = noColor
		base := []string{"FAKE_MISE_LOG=" + log, "FAKE_MISE_MISSING=1"}
		env, err := tools.Prepare(context.Background(), configuration("."), base)
		if err != nil {
			t.Fatal(err)
		}
		calls, _ := os.ReadFile(log)
		color := map[bool]string{true: "1"}[noColor]
		if want := "env --json\ninstall --dry-run-code\ninstall\nNO_COLOR=" + color + "\nenv --json\n"; string(calls) != want {
			t.Fatalf("NoColor %v: calls %q, want %q", noColor, calls, want)
		}
		if output.String() != "installing\n" {
			t.Fatalf("install output %q", output.String())
		}
		if slices.Contains(env, "NO_COLOR=1") {
			t.Fatal("NO_COLOR leaked into the build environment")
		}
	}
}

func TestPrepareStopsBeforeInstall(t *testing.T) {
	tools, log := newFake(t)
	_, err := tools.Prepare(context.Background(), configuration("."), []string{"FAKE_MISE_LOG=" + log, "FAKE_MISE_FAIL=env"})
	if err == nil || !strings.Contains(err.Error(), "failed env") {
		t.Fatalf("got %v, want error with the mise output", err)
	}
	calls, _ := os.ReadFile(log)
	if string(calls) != "env --json\n" {
		t.Fatalf("mise ran after the failed trust check: %q", calls)
	}
}

func TestNewNotFound(t *testing.T) {
	if _, err := New(filepath.Join(t.TempDir(), "missing")); err == nil {
		t.Fatal("expected error")
	}
}

// TestPrepareTrust uses the real mise with its own state and config directories
func TestPrepareTrust(t *testing.T) {
	if _, err := exec.LookPath("mise"); err != nil {
		t.Skip("mise is not installed")
	}
	home, project := t.TempDir(), t.TempDir()
	config := filepath.Join(project, "mise.toml")
	if err := os.WriteFile(config, []byte("[env]\nMB_FROM_MISE = \"yes\"\nMB_CI = \"{{ get_env(name='CI', default='') }}\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	env := append(os.Environ(),
		"CI=true", // the daemon sets it for the builds; mise must still check the trust
		"MISE_STATE_DIR="+filepath.Join(home, "state"),
		"MISE_CONFIG_DIR="+filepath.Join(home, "config"),
		"MISE_DATA_DIR="+filepath.Join(home, "data"),
		"MISE_CACHE_DIR="+filepath.Join(home, "cache"),
		"MISE_GLOBAL_CONFIG_FILE="+filepath.Join(home, "config.toml"),
	)

	for range 2 { // the second run shows that the failed run did not trust the config
		tools, _ := New("")
		if _, err := tools.Prepare(context.Background(), configuration(project), env); err == nil || !strings.Contains(err.Error(), "mise trust") {
			t.Fatalf("got %v, want untrusted config error", err)
		}
	}

	trust := exec.Command("mise", "trust", config)
	trust.Env = env
	if out, err := trust.CombinedOutput(); err != nil {
		t.Fatalf("mise trust: %v: %s", err, out)
	}
	tools, _ := New("")
	got, err := tools.Prepare(context.Background(), configuration(project), env)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(got, "MB_FROM_MISE=yes") {
		t.Fatal("mise environment missing MB_FROM_MISE")
	}
	if !slices.Contains(got, "MB_CI=true") { // after the trust check mise sees CI
		t.Fatalf("mise did not see CI: %q", got)
	}
}
