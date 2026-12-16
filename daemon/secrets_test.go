package daemon

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/monobuild/monobuild/api"
)

const secretValue = "s3cr3t-value"

func writeSecrets(t *testing.T, content string, mode os.FileMode) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "app.env")
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
	return path
}

func outputOf(b *build, configuration string) string {
	var out strings.Builder
	for _, e := range b.events {
		if e.Type == EventOutput && e.Configuration == configuration {
			out.WriteString(e.Data)
		}
	}
	return out.String()
}

func TestOutputMasksSplitValues(t *testing.T) {
	b := newBuild(context.Background(), BuildRequest{}, "", nil, 1<<20, nil)
	b.setSecrets([]string{"pass", "password"})
	for _, chunk := range []string{"user=me pass", "word=x\nnext pa", "ss\n", "tail pass"} {
		b.output("a", "stdout", []byte(chunk))
	}
	if got := outputOf(b, "a"); got != "user=me ***=x\nnext ***\n" {
		t.Fatalf("before flush: %q", got)
	}
	b.flushOutput("a")
	if got := outputOf(b, "a"); !strings.HasSuffix(got, "tail ***") {
		t.Fatalf("after flush: %q", got)
	}
}

func TestOutputLongLineIsNotKept(t *testing.T) {
	b := newBuild(context.Background(), BuildRequest{}, "", nil, 1<<20, nil)
	b.setSecrets([]string{"x-secret"})
	b.output("a", "stdout", []byte(strings.Repeat("y", maxPendingLine+1)))
	if got := outputOf(b, "a"); len(got) != maxPendingLine+1 {
		t.Fatalf("a line longer than the limit must be emitted, got %d bytes", len(got))
	}
}

func TestSecretsInBuild(t *testing.T) {
	file := writeSecrets(t, "# app secrets\n\nAPP_TOKEN="+secretValue+"\nMB_CFG=overridden\n", 0o600)
	dir := t.TempDir()
	marker := `{"label": "a", "commands": ["echo value=$APP_TOKEN cfg=$MB_CFG", "echo $APP_TOKEN >&2", "printf %s $APP_TOKEN"]}`
	if err := os.WriteFile(filepath.Join(dir, ".MONOBUILD"), []byte(marker), 0o644); err != nil {
		t.Fatal(err)
	}
	var historyDir string
	d := startDaemon(t, func(cfg *Config) {
		cfg.AllowedRoots = []string{dir}
		cfg.Secrets = []SecretsConfig{{Path: dir, File: file}, {Client: "other", Path: dir, File: "/missing"}}
		historyDir = cfg.History.Directory
	})
	build := d.create(t, dir)
	events := d.events(t, build.ID)
	if last := events[len(events)-1]; last.Status != StatusSucceeded {
		t.Fatalf("build ended with %+v", last)
	}
	stdout, stderr := output(events, "stdout"), output(events, "stderr")
	// cfg is masked too: every value of the file is a secret, and the config value cfgval would show
	if stdout != "value=*** cfg=***\n***" || stderr != "***\n" {
		t.Fatalf("stdout %q, stderr %q", stdout, stderr)
	}
	err := filepath.WalkDir(historyDir, func(path string, e os.DirEntry, err error) error {
		if err != nil || e.IsDir() {
			return err
		}
		if content, err := os.ReadFile(path); err != nil || strings.Contains(string(content), secretValue) {
			t.Errorf("%s contains the secret (%v)", path, err)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestSecretsFileReadableByOthers(t *testing.T) {
	file := writeSecrets(t, "APP_TOKEN=x\n", 0o644)
	var dir string
	d := startDaemon(t, func(cfg *Config) {
		dir = filepath.Join(cfg.AllowedRoots[0], "ws")
		cfg.Secrets = []SecretsConfig{{Path: dir, File: file}}
	})
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".MONOBUILD"), []byte(`{"label": "a"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	events := d.events(t, d.create(t, dir).ID)
	if last := events[len(events)-1]; last.Status != StatusFailed || !strings.Contains(last.Error, "chmod 600") {
		t.Fatalf("build ended with %+v", last)
	}
}

func TestReadEnvFile(t *testing.T) {
	env, values, err := readEnvFile(writeSecrets(t, "A=1\n# c\n  B = x\nEMPTY=\nC=a=b\n", 0o600))
	if err == nil {
		t.Fatalf("a key with spaces must be refused, got %v %v", env, values)
	}
	if strings.Contains(err.Error(), " x") {
		t.Fatal("the error must not show the line, it can be a secret")
	}
	env, values, err = readEnvFile(writeSecrets(t, "A=1\n# c\nEMPTY=\nC=a=b\n", 0o600))
	if err != nil || strings.Join(env, ",") != "A=1,EMPTY=,C=a=b" || strings.Join(values, ",") != "1,a=b" {
		t.Fatalf("env %v, values %v, %v", env, values, err)
	}
}

func TestLoadConfigSecrets(t *testing.T) {
	if _, err := LoadConfig(writeConfig(t, `{"secrets": [{"path": "/x"}]}`)); err == nil {
		t.Fatal("expected error without file")
	}
	cfg, err := LoadConfig(writeConfig(t, `{"secrets": [{"client": "laptop", "path": "/Users/a/app", "file": "~/app.env"}]}`))
	if err != nil || cfg.Secrets[0].Client != "laptop" || strings.HasPrefix(cfg.Secrets[0].File, "~") {
		t.Fatalf("got %+v, %v", cfg.Secrets, err)
	}
}

func TestSecretsForUpload(t *testing.T) {
	file := writeSecrets(t, "APP_TOKEN="+secretValue+"\n", 0o600)
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{".MONOBUILD": `{"label": "a", "commands": ["echo token=$APP_TOKEN"]}`})
	d := startDaemon(t, func(cfg *Config) { cfg.Secrets = []SecretsConfig{{Path: dir, File: file}} })
	if stdout, _ := runUpload(t, api.NewClient(d.socket), dir); stdout != "token=***\n" {
		t.Fatalf("stdout %q", stdout)
	}
}
