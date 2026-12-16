package daemon

import (
	"net/http"
	"os"
	"testing"
)

func TestDaemonInfo(t *testing.T) {
	d := startDaemon(t, nil)
	if info := decode[Info](t, d.do(t, http.MethodGet, "/v1/daemon", nil)); info.Version != "test" {
		t.Fatalf("got %+v", info)
	}
}

func TestCreateBuildErrors(t *testing.T) {
	d := startDaemon(t, nil)
	valid := d.workspace(t, "label: a\n")
	tests := []struct {
		name   string
		body   any
		status int
		code   string
	}{
		{"unknown field", map[string]any{"workspace": map[string]string{"type": WorkspaceLocalPath, "path": valid}, "x": 1}, http.StatusBadRequest, "INVALID_REQUEST"},
		{"wrong type", BuildRequest{Workspace: Workspace{Type: "git", Path: valid}}, http.StatusUnprocessableEntity, "VALIDATION_FAILED"},
		{"missing path", BuildRequest{Workspace: Workspace{Type: WorkspaceLocalPath, Path: valid + "/missing"}}, http.StatusUnprocessableEntity, "VALIDATION_FAILED"},
		{"outside root", BuildRequest{Workspace: Workspace{Type: WorkspaceLocalPath, Path: os.TempDir()}}, http.StatusForbidden, "PATH_NOT_ALLOWED"},
		{"unknown limit", BuildRequest{Workspace: Workspace{Type: WorkspaceLocalPath, Path: valid}, Limit: "nope"}, http.StatusUnprocessableEntity, "INVALID_BUILD"},
	}
	for _, test := range tests {
		resp := d.do(t, http.MethodPost, "/v1/builds", test.body)
		problem := decode[Problem](t, resp)
		if resp.StatusCode != test.status || problem.Code != test.code || resp.Header.Get("Content-Type") != "application/problem+json" {
			t.Errorf("%s: got %d %+v", test.name, resp.StatusCode, problem)
		}
	}
}

func TestValidationNamesField(t *testing.T) {
	d := startDaemon(t, nil)
	problem := decode[Problem](t, d.do(t, http.MethodPost, "/v1/builds", BuildRequest{Workspace: Workspace{Type: "git", Path: "relative"}}))
	if _, ok := problem.Validation["workspace.type"]; !ok {
		t.Fatalf("got %+v", problem)
	}
	if _, ok := problem.Validation["workspace.path"]; !ok {
		t.Fatalf("got %+v", problem)
	}
}

func TestWorkspaceIsAllowedRoot(t *testing.T) {
	d := startDaemon(t, nil)
	if err := os.WriteFile(d.root+"/.MONOBUILD", []byte("label: a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	d.create(t, d.root)
}

func TestUnknownBuild(t *testing.T) {
	d := startDaemon(t, nil)
	for _, method := range []string{http.MethodGet, http.MethodDelete} {
		resp := d.do(t, method, "/v1/builds/nope", nil)
		if resp.StatusCode != http.StatusNotFound || decode[Problem](t, resp).Code != "BUILD_NOT_FOUND" {
			t.Errorf("%s: got %d", method, resp.StatusCode)
		}
	}
}
