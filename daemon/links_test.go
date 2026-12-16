package daemon

import (
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestLinkInside(t *testing.T) {
	for _, c := range []struct {
		path, target string
		want         bool
	}{
		{"a", "b", true},
		{"a", "./b/c", true},
		{"sub/a", "../b", true},
		{"x/y/a", "../../b/c", true},
		{"a", "../b", false},         // leaves the workspace
		{"sub/a", "../../b", false},  // too many ..
		{"a", "b/../c", false},       // .. after a name: b can be a link
		{"a", "/etc/hosts", false},   // absolute
		{"a", "", false},             // empty
		{"a", "b\\..\\..\\c", false}, // Windows separators
	} {
		if got := linkInside(c.path, c.target); got != c.want {
			t.Errorf("%s -> %s: got %v, want %v", c.path, c.target, got, c.want)
		}
	}
}

func TestCheckLinks(t *testing.T) {
	files := []File{
		{Path: "b", Link: "."},
		{Path: "a", Link: "b/../x"}, // b/.. is the parent of the workspace
		{Path: "lib", Link: "shared"},
		{Path: "lib/inner.txt", SHA256: hashOf("i")}, // below a link: it would be written into shared
		{Path: "ok.txt", SHA256: hashOf("o")},
	}
	kept, refused := CheckLinks(files)
	var keptPaths, refusedPaths []string
	for _, f := range kept {
		keptPaths = append(keptPaths, f.Path)
	}
	for _, f := range refused {
		refusedPaths = append(refusedPaths, f.Path)
	}
	if !slices.Equal(keptPaths, []string{"b", "lib", "ok.txt"}) || !slices.Equal(refusedPaths, []string{"a", "lib/inner.txt"}) {
		t.Fatalf("kept %v, refused %v", keptPaths, refusedPaths)
	}
}

func TestBelowLinkEnds(t *testing.T) {
	for _, p := range []string{"/abs", "/a/b", "../x", "", "a//b"} {
		belowLink(p, map[string]bool{"x": true}) // must return; an absolute path looped for ever
	}
}

func symlink(t *testing.T, target, name string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, name); err != nil {
		t.Fatal(err)
	}
}

func TestManifestLinks(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{"a.txt": "a", "shared/lib.txt": "l"})
	symlink(t, "shared", filepath.Join(dir, "lib"))
	symlink(t, "../a.txt", filepath.Join(dir, "sub", "up"))
	symlink(t, "/etc/hosts", filepath.Join(dir, "abs"))
	symlink(t, "../outside", filepath.Join(dir, "out"))
	files, skipped, err := Manifest(dir, "")
	if err != nil {
		t.Fatal(err)
	}
	links := map[string]string{}
	for _, f := range files {
		if f.Link != "" {
			links[f.Path] = f.Link
			if f.SHA256 != "" || f.Executable {
				t.Errorf("link %s has content fields: %+v", f.Path, f)
			}
		}
	}
	if len(links) != 2 || links["lib"] != "shared" || links["sub/up"] != "../a.txt" {
		t.Fatalf("links %v", links)
	}
	if len(skipped) != 2 || !strings.Contains(strings.Join(skipped, "\n"), "abs (a link to /etc/hosts, which is not inside the workspace)") {
		t.Fatalf("skipped %q", skipped)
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
	client := NewClient(d.socket)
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

func FuzzCheckLinks(f *testing.F) {
	f.Add("a", "b/../x", "b", ".")
	f.Add("/abs", "../x", "sub/a", "../../y")
	f.Fuzz(func(t *testing.T, p1, l1, p2, l2 string) {
		kept, refused := CheckLinks([]File{{Path: p1, Link: l1}, {Path: p2, Link: l2}})
		if len(kept)+len(refused) != 2 {
			t.Fatalf("lost entries: %v %v", kept, refused)
		}
		for _, k := range kept {
			if k.Link != "" && (strings.HasPrefix(k.Link, "/") || strings.Contains(k.Link, "\\")) {
				t.Fatalf("kept %+v", k)
			}
		}
	})
}
