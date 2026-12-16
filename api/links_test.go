package api

import (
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
