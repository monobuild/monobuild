package daemon

import (
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/monobuild/monobuild/api"
)

func symlink(t *testing.T, target, name string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, name); err != nil {
		t.Fatal(err)
	}
}

func TestCreateRefusesBadLinks(t *testing.T) {
	d := startDaemon(t, nil)
	for name, files := range map[string][]File{
		"escape":      {{Path: "a", Link: "../x"}},
		"chain":       {{Path: "b", Link: "."}, {Path: "a", Link: "b/../x"}},
		"below link":  {{Path: "lib", Link: "shared"}, {Path: "lib/x", SHA256: hashOf("x")}},
		"with hash":   {{Path: "a", Link: "b", SHA256: hashOf("x")}},
		"link marker": {{Path: ".MONOBUILD", Link: "shared/.MONOBUILD"}},
	} {
		request := BuildRequest{Workspace: Workspace{Type: WorkspaceUpload, Path: "/client/dir", Files: files}}
		if resp := d.do(t, http.MethodPost, "/v1/builds", request); resp.StatusCode != http.StatusUnprocessableEntity {
			t.Errorf("%s: status %d, want 422", name, resp.StatusCode)
		}
	}
}

func TestUploadLinks(t *testing.T) {
	d := startDaemon(t, nil)
	client := api.NewClient(d.socket)
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		".MONOBUILD":     `{"label": "a", "commands": ["cat lib/lib.txt sub/up", "test -L lib"]}`,
		"a.txt":          "from-a\n",
		"shared/lib.txt": "from-lib\n",
		"b.txt":          "from-b\n",
	})
	symlink(t, "shared", filepath.Join(dir, "lib"))
	symlink(t, "../a.txt", filepath.Join(dir, "sub", "up"))
	if stdout, _ := runUpload(t, client, dir); stdout != "from-lib\nfrom-a\n" {
		t.Fatalf("first build: %q", stdout)
	}

	// another target, a link that becomes a file, a file that becomes a link
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(os.Remove(filepath.Join(dir, "sub", "up")))
	symlink(t, "../b.txt", filepath.Join(dir, "sub", "up"))
	must(os.Remove(filepath.Join(dir, "lib")))
	writeFiles(t, dir, map[string]string{"lib/lib.txt": "plain\n"})
	must(os.Remove(filepath.Join(dir, "a.txt")))
	symlink(t, "b.txt", filepath.Join(dir, "a.txt"))
	writeFiles(t, dir, map[string]string{".MONOBUILD": `{"label": "a", "commands": ["cat lib/lib.txt sub/up a.txt", "test ! -L lib", "test -L a.txt"]}`})
	if stdout, _ := runUpload(t, client, dir); stdout != "plain\nfrom-b\nfrom-b\n" {
		t.Fatalf("second build: %q", stdout)
	}
}
