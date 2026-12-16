package main

import (
	"encoding/json/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/monobuild/monobuild"
)

func TestMigrate(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	yamlMarker := "# the app\nlabel: app\nparallel: yes\ndependencies: [lib]\ncommands:\n  - echo $PORT\nenvironment:\n  PORT: 08080\n  RATIO: 1.0\n  ON: on\n"
	writeFiles(t, map[string]string{
		"app/.MONOBUILD": yamlMarker,
		"lib/.MONOBUILD": `{"label": "lib"}`,
	})
	if err := os.Chmod("app/.MONOBUILD", 0o640); err != nil {
		t.Fatal(err)
	}
	if err := Migrate(".MONOBUILD"); err != nil {
		t.Fatal(err)
	}
	content, err := os.ReadFile("app/.MONOBUILD")
	if err != nil {
		t.Fatal(err)
	}
	var bc monobuild.BuildConfiguration
	if err := json.Unmarshal(content, &bc); err != nil {
		t.Fatalf("%v: %s", err, content)
	}
	want := map[string]string{"PORT": "08080", "RATIO": "1.0", "ON": "on"} // strings keep their text
	if bc.Label != "app" || !bc.Parallel || bc.Dependencies[0] != "lib" || bc.Commands[0] != "echo $PORT" || len(bc.Environment) != 3 {
		t.Fatalf("got %+v", bc)
	}
	for k, v := range want {
		if bc.Environment[k] != v {
			t.Errorf("%s = %q, want %q", k, bc.Environment[k], v)
		}
	}
	if stat, err := os.Stat("app/.MONOBUILD"); err != nil || stat.Mode().Perm() != 0o640 {
		t.Errorf("mode not kept: %v %v", stat.Mode(), err)
	}
	if lib, _ := os.ReadFile("lib/.MONOBUILD"); string(lib) != `{"label": "lib"}` {
		t.Errorf("a JSON marker was changed: %s", lib)
	}
	if leftovers, _ := filepath.Glob("app/.monobuild-migrate-*"); len(leftovers) > 0 {
		t.Errorf("temporary files left: %v", leftovers)
	}

	writeFiles(t, map[string]string{"bad/.MONOBUILD": "label: bad\ncomands: [x]\n"})
	if err := Migrate(".MONOBUILD"); err == nil || !strings.Contains(err.Error(), "comands") {
		t.Errorf("unknown key: got %v", err)
	}
	if bad, _ := os.ReadFile("bad/.MONOBUILD"); !strings.Contains(string(bad), "comands") {
		t.Errorf("a marker that failed was changed: %s", bad)
	}
}

// writeFiles writes files relative to the current directory
func writeFiles(t *testing.T, files map[string]string) {
	t.Helper()
	for name, content := range files {
		if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}
