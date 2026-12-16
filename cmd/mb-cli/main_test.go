package main

import (
	"os"
	"os/exec"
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
	for _, test := range []struct {
		name string
		env  []string
		args []string
		want string // in the output; empty: the command succeeds
	}{
		{"cli prefix", []string{"MONOBUILD_CLI_LOG_LEVEL=trace"}, []string{"help"}, `level string "trace"`},
		{"flag wins", []string{"MONOBUILD_CLI_LOG_LEVEL=trace"}, []string{"help", "--log-level", "warn"}, ""},
		{"old prefix ignored", []string{"MONOBUILD_LOG_LEVEL=trace"}, []string{"help"}, ""},
		{"no daemon commands", nil, []string{"daemon"}, `unknown verb: "daemon"`},
		{"unknown verb", nil, []string{"inti"}, "did you mean init?"},
		{"missing operand", nil, []string{"artifact", "get"}, "usage: mb-cli artifact get <build-id>"},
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
