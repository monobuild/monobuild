package daemon

import (
	"errors"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/monobuild/monobuild/api"
)

// git runs git in dir with a fixed author
func git(t *testing.T, dir string, args ...string) {
	t.Helper()
	args = append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@example.com"}, args...)
	if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v: %s", args, err, out)
	}
}

// writeCommit writes content to v.txt and commits it
func writeCommit(t *testing.T, dir, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, "v.txt"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	git(t, dir, "add", ".")
	git(t, dir, "commit", "--quiet", "-m", content)
}

func TestWatchBuildsNewCommits(t *testing.T) {
	d := startDaemon(t, func(c *Config) { c.Watch.Interval = 10 * time.Millisecond })
	dir := d.workspace(t, `{"label": "a", "commands": ["cat v.txt"]}`)
	git(t, dir, "init", "--quiet")
	writeCommit(t, dir, "one")

	request := BuildRequest{Workspace: Workspace{Type: WorkspaceLocalPath, Path: dir}}
	resp := d.do(t, http.MethodPost, "/v1/watches", request)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create: %d %+v", resp.StatusCode, decode[Problem](t, resp))
	}
	watch := decode[Watch](t, resp)
	if resp := d.do(t, http.MethodPost, "/v1/watches", request); resp.StatusCode != http.StatusOK {
		t.Fatalf("replace: %d", resp.StatusCode)
	} else {
		watch = decode[Watch](t, resp)
	}
	if list := decode[WatchList](t, d.do(t, http.MethodGet, "/v1/watches", nil)); len(list.Items) != 1 || list.Items[0].ID != watch.ID {
		t.Fatalf("list after replace: %+v", list)
	}

	writeCommit(t, dir, "two")
	if err := os.WriteFile(filepath.Join(dir, "v.txt"), []byte("not committed"), 0o644); err != nil {
		t.Fatal(err)
	}
	var got Watch
	for range 500 {
		if got = decode[Watch](t, d.do(t, http.MethodGet, "/v1/watches/"+watch.ID, nil)); got.LastBuild != "" || got.Error != "" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if got.LastBuild == "" || got.Commit == watch.Commit {
		t.Fatalf("no build for the new commit: %+v", got)
	}
	events := d.events(t, got.LastBuild)
	if out := output(events, "stdout"); out != "two" {
		t.Errorf("the build saw %q, want the committed content", out)
	}
	build := decode[Build](t, d.do(t, http.MethodGet, "/v1/builds/"+got.LastBuild, nil))
	if build.Status != StatusSucceeded || build.Workspace.Type != WorkspaceCommit || build.Workspace.Commit != got.Commit || build.Workspace.Path != watch.Workspace.Path {
		t.Errorf("build: %+v", build)
	}

	if resp := d.do(t, http.MethodDelete, "/v1/watches/"+watch.ID, nil); resp.StatusCode != http.StatusNoContent {
		t.Errorf("delete: %d", resp.StatusCode)
	}
	if resp := d.do(t, http.MethodGet, "/v1/watches/"+watch.ID, nil); resp.StatusCode != http.StatusNotFound {
		t.Errorf("get after delete: %d", resp.StatusCode)
	}
}

func TestWatchRefused(t *testing.T) {
	d := startDaemon(t, nil)
	plain := d.workspace(t, `{"label": "a"}`)
	for name, test := range map[string]struct {
		request BuildRequest
		code    string
	}{
		"not a repository": {BuildRequest{Workspace: Workspace{Type: WorkspaceLocalPath, Path: plain}}, "NOT_A_GIT_REPOSITORY"},
		"upload":           {BuildRequest{Workspace: Workspace{Type: WorkspaceUpload, Path: "/x", Files: []File{{Path: "a", SHA256: strings.Repeat("a", 64)}}}}, "VALIDATION_FAILED"},
		"outside the root": {BuildRequest{Workspace: Workspace{Type: WorkspaceLocalPath, Path: os.TempDir()}}, "PATH_NOT_ALLOWED"},
	} {
		if _, code := problemCode(t, d.do(t, http.MethodPost, "/v1/watches", test.request)); code != test.code {
			t.Errorf("%s: code %s, want %s", name, code, test.code)
		}
	}
	if _, code := problemCode(t, d.do(t, http.MethodDelete, "/v1/watches/x", nil)); code != "WATCH_NOT_FOUND" {
		t.Errorf("delete unknown: %s", code)
	}
}

func TestRemoteRefusesWatches(t *testing.T) {
	d, address, roots, token := startRemote(t)
	client, _ := api.NewRemoteClient(address, token, roots)
	dir := d.workspace(t, `{"label": "a"}`)
	var problem *Problem
	if _, err := client.CreateWatch(t.Context(), request(dir)); !errors.As(err, &problem) || problem.Code != "WATCH_NOT_ALLOWED" {
		t.Errorf("create: %v", err)
	}
	if _, err := client.Watches(t.Context()); !errors.As(err, &problem) || problem.Code != "WATCH_NOT_ALLOWED" {
		t.Errorf("list: %v", err)
	}
	if err := client.DeleteWatch(t.Context(), "x"); !errors.As(err, &problem) || problem.Code != "WATCH_NOT_ALLOWED" {
		t.Errorf("delete: %v", err)
	}
}
