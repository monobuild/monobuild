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
		{"help", nil, []string{"help"}, ""},
		{"server prefix", []string{"MONOBUILD_SERVER_DAEMON_CONFIG=" + missing}, nil, missing},
		{"server flag", nil, []string{"-daemon-config", missing}, missing},
		{"cli prefix ignored", []string{"MONOBUILD_CLI_DAEMON_CONFIG=" + missing}, []string{"-daemon-config", missing + "x"}, missing + "x"},
		{"no client commands", nil, []string{"init"}, `unknown verb: "init"`},
		{"unknown verb", nil, []string{"statu"}, "did you mean status?"},
		{"missing operand", nil, []string{"token"}, "usage: monobuild token <name>"},
		{"extra operand", nil, []string{"status", "x"}, `unexpected arguments ["x"]`},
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
