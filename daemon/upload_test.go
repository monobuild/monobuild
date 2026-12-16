package daemon

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/monobuild/monobuild/api"
)

func writeFiles(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, content := range files {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		mode := os.FileMode(0o644)
		if strings.HasSuffix(name, ".sh") {
			mode = 0o755
		}
		if err := os.WriteFile(path, []byte(content), mode); err != nil {
			t.Fatal(err)
		}
	}
}

func hashOf(content string) string {
	sum := sha256.Sum256([]byte(content))
	return hex.EncodeToString(sum[:])
}

func runUpload(t *testing.T, client *Client, dir string) (stdout, stderr string) {
	t.Helper()
	files, _, err := api.Manifest(dir, "")
	if err != nil {
		t.Fatal(err)
	}
	var out, errOut bytes.Buffer
	request := BuildRequest{Workspace: Workspace{Type: WorkspaceUpload, Path: dir, Files: files}}
	if err := client.Run(context.Background(), request, &out, &errOut); err != nil {
		t.Fatalf("%v; stderr %s", err, errOut.String())
	}
	return out.String(), errOut.String()
}

func TestUploadBuild(t *testing.T) {
	d := startDaemon(t, nil)
	client := api.NewClient(d.socket)
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		".MONOBUILD":     `{"label": "root", "dependencies": ["lib"], "commands": ["./run.sh", "if test ! -e old.txt; then echo old gone; fi"]}`,
		"run.sh":         "#!/bin/sh\necho run $(cat data/value.txt)\n",
		"data/value.txt": "one",
		"old.txt":        "x",
		"lib/.MONOBUILD": `{"label": "lib", "commands": ["echo lib"]}`,
	})
	if err := os.Chmod(filepath.Join(dir, "run.sh"), 0o755); err != nil {
		t.Fatal(err)
	}

	stdout, stderr := runUpload(t, client, dir)
	if !strings.Contains(stderr, "uploading 5 files") || !strings.Contains(stdout, "lib\n") || !strings.Contains(stdout, "run one\n") {
		t.Fatalf("first build: stdout %q, stderr %q", stdout, stderr)
	}
	if strings.Contains(stdout, "old gone") {
		t.Fatal("old.txt must exist in the first build")
	}

	if _, stderr = runUpload(t, client, dir); strings.Contains(stderr, "uploading") {
		t.Fatalf("nothing changed, but: %q", stderr)
	}

	writeFiles(t, dir, map[string]string{"data/value.txt": "two"})
	if err := os.Remove(filepath.Join(dir, "old.txt")); err != nil {
		t.Fatal(err)
	}
	stdout, stderr = runUpload(t, client, dir)
	if !strings.Contains(stderr, "uploading 1 files") || !strings.Contains(stdout, "run two\n") || !strings.Contains(stdout, "old gone\n") {
		t.Fatalf("third build: stdout %q, stderr %q", stdout, stderr)
	}

	list := decode[BuildList](t, d.do(t, http.MethodGet, "/v1/builds", nil))
	if got := list.Items[0]; got.Workspace.Type != WorkspaceUpload || got.Workspace.Path != dir || len(got.Workspace.Files) != 0 {
		t.Fatalf("build resource %+v must omit the files", got.Workspace)
	}
}

func TestUploadSync(t *testing.T) {
	u, err := newUploads(t.TempDir(), 30, 1<<30)
	if err != nil {
		t.Fatal(err)
	}
	put := func(content string) File {
		if _, err := u.put(hashOf(content), strings.NewReader(content)); err != nil {
			t.Fatal(err)
		}
		return File{SHA256: hashOf(content)}
	}
	file := func(path, content string) File { f := put(content); f.Path = path; return f }

	dir, err := u.sync("k", []File{file("src/a.go", "a"), file("gone", "g"), file("tool", "t")})
	if err != nil {
		t.Fatal(err)
	}
	writeFiles(t, dir, map[string]string{"out/bin": "built", "src/a.go": "changed by the build"})

	tool := file("tool", "t")
	tool.Executable = true
	if _, err := u.sync("k", []File{file("src/a.go", "a"), file("gone/now-a-dir", "d"), tool}); err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]string{"out/bin": "built", "src/a.go": "a", "gone/now-a-dir": "d"} {
		if got, err := os.ReadFile(filepath.Join(dir, path)); err != nil || string(got) != want {
			t.Errorf("%s: got %q, %v; want %q", path, got, err, want)
		}
	}
	if info, err := os.Stat(filepath.Join(dir, "tool")); err != nil || info.Mode().Perm() != 0o755 {
		t.Errorf("tool: %v %v", info, err)
	}
}

func TestPutBlob(t *testing.T) {
	d := startDaemon(t, nil)
	hash := hashOf("content")
	put := func(body string) *http.Response {
		req, _ := http.NewRequestWithContext(t.Context(), http.MethodPut, "http://daemon/v1/blobs/"+hash, strings.NewReader(body))
		resp, err := d.client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		return resp
	}
	if resp := put("other"); resp.StatusCode != http.StatusUnprocessableEntity || decode[Problem](t, resp).Code != "HASH_MISMATCH" {
		t.Fatalf("mismatch: %d", resp.StatusCode)
	}
	for _, want := range []int{http.StatusCreated, http.StatusNoContent} {
		if resp := put("content"); resp.StatusCode != want {
			t.Fatalf("got %d, want %d", resp.StatusCode, want)
		}
	}
	if resp := d.do(t, http.MethodPut, "/v1/blobs/NOTAHASH", nil); resp.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("invalid hash: %d", resp.StatusCode)
	}
}

func TestUploadValidation(t *testing.T) {
	d := startDaemon(t, nil)
	hash := hashOf("x")
	bad := []File{{Path: "../x", SHA256: hash}, {Path: "/abs", SHA256: hash}, {Path: "a/../b", SHA256: hash}, {Path: "a//b", SHA256: hash},
		{Path: "ok", SHA256: hash}, {Path: "ok", SHA256: hash}, {Path: "short", SHA256: "abc"}, {Path: ".", SHA256: hash}}
	problem := decode[Problem](t, d.do(t, http.MethodPost, "/v1/builds", BuildRequest{Workspace: Workspace{Type: WorkspaceUpload, Path: "/c", Files: bad}}))
	var fields []string
	for field := range problem.Validation {
		fields = append(fields, field)
	}
	slices.Sort(fields)
	want := []string{"workspace.files[0].path", "workspace.files[1].path", "workspace.files[2].path", "workspace.files[3].path",
		"workspace.files[5].path", "workspace.files[6].sha256", "workspace.files[7].path"}
	if !slices.Equal(fields, want) {
		t.Fatalf("got %v", fields)
	}
}

func TestUploadMissingBlobs(t *testing.T) {
	d := startDaemon(t, nil)
	hash := hashOf("never uploaded")
	resp := d.do(t, http.MethodPost, "/v1/builds", BuildRequest{Workspace: Workspace{Type: WorkspaceUpload, Path: "/c", Files: []File{{Path: ".MONOBUILD", SHA256: hash}}}})
	if problem := decode[Problem](t, resp); resp.StatusCode != http.StatusConflict || problem.Code != "BLOBS_MISSING" || !slices.Equal(problem.Missing, []string{hash}) {
		t.Fatalf("got %d %+v", resp.StatusCode, problem)
	}
}

func TestUploadPrune(t *testing.T) {
	u, err := newUploads(t.TempDir(), 30, 1<<30)
	if err != nil {
		t.Fatal(err)
	}
	for _, content := range []string{"used", "old", "new"} {
		if _, err := u.put(hashOf(content), strings.NewReader(content)); err != nil {
			t.Fatal(err)
		}
	}
	keep, err := u.sync("keep", []File{{Path: "f", SHA256: hashOf("used")}})
	if err != nil {
		t.Fatal(err)
	}
	stale, err := u.sync("stale", []File{{Path: "f", SHA256: hashOf("old")}})
	if err != nil {
		t.Fatal(err)
	}
	state, _ := readState(stale + ".json")
	state.Used = time.Now().Add(-31 * 24 * time.Hour)
	if err := writeState(stale+".json", state); err != nil {
		t.Fatal(err)
	}

	// two days later: the blob of the stale workspace and the unused blob are old enough
	if err := u.prune(time.Now().Add(48 * time.Hour)); err != nil {
		t.Fatal(err)
	}
	exists := func(path string) bool { _, err := os.Stat(path); return err == nil }
	if !exists(keep) || exists(stale) || !exists(u.blobPath(hashOf("used"))) || exists(u.blobPath(hashOf("old"))) || exists(u.blobPath(hashOf("new"))) {
		t.Fatal("prune kept or removed the wrong files")
	}
}

func TestManifest(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{"a.txt": "a", "tool.sh": "#!/bin/sh\n", ".jj/repo": "x", ".git/HEAD": "x", "sub/b": "b"})
	if err := os.Symlink("a.txt", filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	files, skipped, err := api.Manifest(dir, "")
	if err != nil {
		t.Fatal(err)
	}
	var paths []string
	for _, f := range files {
		paths = append(paths, f.Path)
		if f.Path == "tool.sh" && !f.Executable || f.Path == "a.txt" && (f.Executable || f.SHA256 != hashOf("a")) {
			t.Errorf("file %+v", f)
		}
	}
	if !slices.Equal(paths, []string{"a.txt", "link", "sub/b", "tool.sh"}) || len(skipped) != 0 { // link stays inside: sent
		t.Fatalf("paths %v, skipped %v", paths, skipped)
	}
}

func TestManifestGit(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull) // the excludes of the user must not change the result
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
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
		".gitignore": "ignored.txt\nbuild/\n", "tracked": "t", "deleted": "d", "new.txt": "n",
		"ignored.txt": "i", "build/out": "o", "sub/.gitignore": "local\n", "sub/local": "l", "sub/kept": "k",
	})
	git("add", "tracked", "deleted")
	if err := os.Remove(filepath.Join(dir, "deleted")); err != nil {
		t.Fatal(err)
	}
	files, _, err := api.Manifest(dir, "")
	if err != nil {
		t.Fatal(err)
	}
	var paths []string
	for _, f := range files {
		paths = append(paths, f.Path)
	}
	if want := []string{".gitignore", "new.txt", "sub/.gitignore", "sub/kept", "tracked"}; !slices.Equal(paths, want) {
		t.Fatalf("got %v, want %v", paths, want)
	}
}
