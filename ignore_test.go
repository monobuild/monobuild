package monobuild

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestLoadConfigurationsIgnoreFile(t *testing.T) {
	dir := t.TempDir()
	for name, content := range map[string]string{
		".MONOBUILD":                  `{"label": "main"}`,
		".monobuildignore":            "/samples/\n",
		"samples/a/.MONOBUILD":        `{"label": "sample"}`,
		"lib/.MONOBUILD":              `{"label": "lib"}`,
		"lib/.monobuildignore":        "fixtures\n",
		"lib/fixtures/x/.MONOBUILD":   `{"label": "fixture"}`,
		"other/samples/b/.MONOBUILD":  `{"label": "nested samples"}`, // the leading / binds the pattern to the root folder
		"other/fixtures/c/.MONOBUILD": `{"label": "other fixtures"}`, // the rule of lib/.monobuildignore stays in lib
	} {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	mb := NewMonoBuild(dir)
	if err := mb.LoadConfigurations(); err != nil {
		t.Fatal(err)
	}
	var labels []string
	for _, c := range mb.configurations {
		labels = append(labels, c.Label)
	}
	slices.Sort(labels)
	if want := []string{"lib", "main", "nested samples", "other fixtures"}; !slices.Equal(labels, want) {
		t.Errorf("got %v, want %v", labels, want)
	}
}
