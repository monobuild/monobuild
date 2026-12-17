package daemon

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestJobRequest covers the fields that a coordinator sends: one configuration without its dependencies, and secrets
func TestJobRequest(t *testing.T) {
	var historyDir string
	d := startDaemon(t, func(cfg *Config) { historyDir = cfg.History.Directory })
	dir := d.workspace(t, `{"label": "b", "dependencies": ["a"], "artifacts": ["app"], "commands": ["echo token=$JOB_TOKEN", "printf x > app", "chmod +x app"]}`)
	writeFiles(t, dir, map[string]string{"a/.MONOBUILD": `{"label": "a", "requires": ["missing"], "commands": ["exit 1"]}`})

	request := BuildRequest{Workspace: Workspace{Type: WorkspaceLocalPath, Path: dir}, Limit: "b", SkipDependencies: true, Secrets: map[string]string{"JOB_TOKEN": secretValue}}
	resp := d.do(t, http.MethodPost, "/v1/builds", request)
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusCreated || strings.Contains(string(body), secretValue) {
		t.Fatalf("status %d, the build resource must not have the secret: %s", resp.StatusCode, body)
	}
	var build Build
	if err := json.Unmarshal(body, &build); err != nil {
		t.Fatal(err)
	}
	events := d.events(t, build.ID)
	if last := events[len(events)-1]; last.Status != StatusSucceeded || output(events, "stdout") != "token=***\n" {
		t.Fatalf("build ended with %+v, stdout %q", last, output(events, "stdout"))
	}
	build = decode[Build](t, d.do(t, http.MethodGet, "/v1/builds/"+build.ID, nil))
	if c := configurationOf(&build, "a"); c.Status != ConfigurationSkipped {
		t.Fatalf("the dependency must be skipped: %+v", c)
	}
	if len(build.Artifacts) != 1 || !build.Artifacts[0].Executable {
		t.Fatalf("artifacts %+v", build.Artifacts)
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

	for field, request := range map[string]BuildRequest{
		"skipDependencies": {Workspace: request.Workspace, SkipDependencies: true},
		"secrets":          {Workspace: request.Workspace, Secrets: map[string]string{"1BAD": "x"}},
	} {
		resp := d.do(t, http.MethodPost, "/v1/builds", request)
		if problem := decode[Problem](t, resp); resp.StatusCode != http.StatusUnprocessableEntity || problem.Validation[field].Error == "" {
			t.Errorf("%s: status %d, %+v", field, resp.StatusCode, problem)
		}
	}
	resp = d.do(t, http.MethodPost, "/v1/watches", BuildRequest{Workspace: request.Workspace, Secrets: map[string]string{"A": "x"}})
	if problem := decode[Problem](t, resp); resp.StatusCode != http.StatusUnprocessableEntity || problem.Validation["secrets"].Error == "" {
		t.Errorf("watch with secrets: status %d, %+v", resp.StatusCode, problem)
	}
}
