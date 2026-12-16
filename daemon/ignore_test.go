package daemon

import (
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"

	"github.com/monobuild/monobuild/api"
)

func manifestPaths(t *testing.T, dir string) []string {
	t.Helper()
	files, _, err := api.Manifest(dir, "")
	if err != nil {
		t.Fatal(err)
	}
	var paths []string
	for _, f := range files {
		paths = append(paths, f.Path)
	}
	return paths
}

func needGit(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
}

func TestIgnoreFileWithoutRepository(t *testing.T) {
	needGit(t)
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		api.IgnoreFile:          "*.log\n!keep.log\nassets/\n**/tmp\n",
		"a.go":                  "a",
		"debug.log":             "d",
		"keep.log":              "k",
		"assets/big.bin":        "b",
		"src/tmp/x":             "x",
		"src/main.go":           "m",
		"sub/" + api.IgnoreFile: "local.txt\n",
		"sub/local.txt":         "l",
		"sub/kept.txt":          "k",
		"other/local.txt":       "o", // the rule of sub/ applies only there
		".jj/repo/store/file":   "j",
	})
	want := []string{api.IgnoreFile, "a.go", "keep.log", "other/local.txt", "src/main.go", "sub/" + api.IgnoreFile, "sub/kept.txt"}
	if got := manifestPaths(t, dir); !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestIgnoreFileInRepository(t *testing.T) {
	needGit(t)
	dir := t.TempDir()
	git := func(args ...string) {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	git("init", "-q")
	writeFiles(t, dir, map[string]string{
		".gitignore": "ignored.txt\n", api.IgnoreFile: "testdata/\n",
		"main.go": "m", "testdata/huge.bin": "h", "ignored.txt": "i",
	})
	git("add", "main.go", "testdata/huge.bin", ".gitignore")
	want := []string{".gitignore", api.IgnoreFile, "main.go"} // tracked testdata is left out; .gitignore still counts
	if got := manifestPaths(t, dir); !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestIgnoreFileNeedsGit(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{"a.go": "a"})
	if got := manifestPaths(t, dir); !slices.Equal(got, []string{"a.go"}) {
		t.Fatalf("without an ignore file git is not needed: %v", got)
	}
	writeFiles(t, dir, map[string]string{api.IgnoreFile: "*.log\n"})
	if _, _, err := api.Manifest(dir, ""); err == nil || !strings.Contains(err.Error(), "needs git") {
		t.Fatalf("got %v", err)
	}
}
