package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestMain(m *testing.M) {
	if os.Getenv("MONOBUILD_TEST_MAIN") == "1" { // the test binary runs as monobuild
		main()
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// runMain runs main with args and only the given environment
func runMain(t *testing.T, env []string, args ...string) (string, error) {
	t.Helper()
	cmd := exec.Command(os.Args[0], args...)
	cmd.Env = append([]string{"MONOBUILD_TEST_MAIN=1", "HOME=" + t.TempDir(), "PATH=" + os.Getenv("PATH")}, env...)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func TestFlagsAndEnvironment(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing.json")
	for _, test := range []struct {
		name string
		env  []string
		args []string
		want string // in the output; empty: the command succeeds
	}{
		{"cli prefix", []string{"MONOBUILD_CLI_LOG_LEVEL=trace"}, []string{"help"}, `level string "trace"`},
		{"flag wins", []string{"MONOBUILD_CLI_LOG_LEVEL=trace"}, []string{"help", "--log-level", "warn"}, ""},
		{"old prefix ignored", []string{"MONOBUILD_LOG_LEVEL=trace"}, []string{"help"}, ""},
		{"server prefix", []string{"MONOBUILD_SERVER_DAEMON_CONFIG=" + missing}, []string{"daemon"}, missing},
		{"server flag", nil, []string{"daemon", "-daemon-config", missing}, missing},
		{"unknown verb", nil, []string{"deamon"}, "did you mean daemon?"},
		{"missing operand", nil, []string{"daemon", "token"}, "usage: monobuild daemon token <name>"},
		{"extra operand", nil, []string{"init", "x"}, `unexpected arguments ["x"]`},
	} {
		out, err := runMain(t, test.env, test.args...)
		if test.want == "" {
			if err != nil {
				t.Errorf("%s: %v: %s", test.name, err, out)
			}
			continue
		}
		if err == nil || !strings.Contains(out, test.want) {
			t.Errorf("%s: want error with %q, got %v: %s", test.name, test.want, err, out)
		}
	}
}
