package daemon

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/monobuild/monobuild/api"
	"gocloud.dev/blob/memblob"
)

const artifactMarker = `{"label": "app", "dependencies": ["lib"], "artifacts": ["dist/*.txt", "bin/app", "../outside", "missing/*"], "commands": ["mkdir -p dist bin", "echo a > dist/a.txt", "echo b > dist/b.txt", "echo app > bin/app", "ln -s /etc/hosts dist/link.txt"]}`

func artifactWorkspace(t *testing.T, d *testDaemon) string {
	t.Helper()
	dir := d.workspace(t, artifactMarker)
	writeFiles(t, dir, map[string]string{
		"lib/.MONOBUILD":    `{"label": "lib", "artifacts": ["out.bin"], "commands": ["printf lib > out.bin"]}`,
		"broken/.MONOBUILD": `{"label": "broken", "dependencies": ["app"], "artifacts": ["never"], "commands": ["touch never", "exit 1"]}`,
	})
	return dir
}

func artifactPaths(artifacts []Artifact) []string {
	var paths []string
	for _, a := range artifacts {
		paths = append(paths, a.Path)
	}
	slices.Sort(paths)
	return paths
}

func TestArtifacts(t *testing.T) {
	for name, bucket := range map[string]string{"file": "", "mem": "mem://"} {
		t.Run(name, func(t *testing.T) {
			d := startDaemon(t, func(cfg *Config) { cfg.Artifacts.Bucket = bucket })
			build := d.create(t, artifactWorkspace(t, d))
			events := d.events(t, build.ID)
			client := api.NewClient(d.socket)

			artifacts, err := client.Artifacts(t.Context(), build.ID)
			if err != nil {
				t.Fatal(err)
			}
			if got, want := artifactPaths(artifacts), []string{"bin/app", "dist/a.txt", "dist/b.txt", "lib/out.bin"}; !slices.Equal(got, want) {
				t.Fatalf("artifacts %v, want %v (links and failed configurations are not kept)", got, want)
			}
			stderr := output(events, "stderr")
			if !strings.Contains(stderr, `"../outside" leaves the directory`) || !strings.Contains(stderr, `"missing/*" matches no file`) {
				t.Fatalf("stderr %q", stderr)
			}
			for _, a := range artifacts {
				var content bytes.Buffer
				if err := client.DownloadArtifact(t.Context(), build.ID, a.Path, &content); err != nil {
					t.Fatal(err)
				}
				if hashOf(content.String()) != a.SHA256 || int64(content.Len()) != a.Size {
					t.Errorf("%s: content %q does not match %+v", a.Path, content.String(), a)
				}
			}
			if err := client.DownloadArtifact(t.Context(), build.ID, "dist/link.txt", io.Discard); err == nil {
				t.Fatal("an artifact that was not kept must not be served")
			}
		})
	}
}

func TestArtifactLimit(t *testing.T) {
	d := startDaemon(t, func(cfg *Config) { cfg.Artifacts.MaxBytes = 10 })
	dir := d.workspace(t, `{"label": "a", "artifacts": ["*.out"], "commands": ["printf 12345678 > a.out", "printf 12345678 > b.out"]}`)
	build := d.create(t, dir)
	events := d.events(t, build.ID)
	got := decode[Build](t, d.do(t, http.MethodGet, "/v1/builds/"+build.ID, nil))
	if len(got.Artifacts) != 1 || !strings.Contains(output(events, "stderr"), "reached artifacts.maxBytes") {
		t.Fatalf("artifacts %v, stderr %q", got.Artifacts, output(events, "stderr"))
	}
}

func TestArtifactsNeedHistory(t *testing.T) {
	d := startDaemon(t, func(cfg *Config) { cfg.History.Disabled = true })
	events := d.events(t, d.create(t, d.workspace(t, `{"label": "a", "artifacts": ["x"], "commands": ["touch x"]}`)).ID)
	if !strings.Contains(output(events, "stderr"), "history is off") {
		t.Fatalf("stderr %q", output(events, "stderr"))
	}
}

func TestArtifactDownloadInWebUI(t *testing.T) {
	d, web := startWeb(t)
	build := d.create(t, d.workspace(t, `{"label": "a", "artifacts": ["page.html"], "commands": ["echo '<script>alert(1)</script>' > page.html"]}`))
	d.events(t, build.ID)
	if _, body := webBody(t, web+"/builds/"+build.ID); !strings.Contains(body, `href="/builds/`+build.ID+`/artifacts/page.html" download`) {
		t.Fatalf("no download link:\n%s", body)
	}
	resp := webGet(t, web+"/builds/"+build.ID+"/artifacts/page.html", "")
	_ = resp.Body.Close()
	if resp.Header.Get("Content-Type") != "application/octet-stream" || !strings.HasPrefix(resp.Header.Get("Content-Disposition"), "attachment") ||
		resp.Header.Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("an artifact must be a download, never a page: %v", resp.Header)
	}
}

func TestRemoveArtifacts(t *testing.T) {
	s := New(Config{}, "test")
	s.artifacts = memblob.OpenBucket(nil)
	ctx := context.Background()
	for _, key := range []string{"OLD/a", "OLD/dir/b", "KEEP/a"} {
		if err := s.artifacts.WriteAll(ctx, key, []byte("x"), nil); err != nil {
			t.Fatal(err)
		}
	}
	s.removeArtifacts([]string{"OLD"})
	for key, want := range map[string]bool{"OLD/a": false, "OLD/dir/b": false, "KEEP/a": true} {
		if got, _ := s.artifacts.Exists(ctx, key); got != want {
			t.Errorf("%s: exists %v, want %v", key, got, want)
		}
	}
}

func TestArtifactsInUpload(t *testing.T) {
	d := startDaemon(t, nil)
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{".MONOBUILD": `{"label": "a", "artifacts": ["out/*"], "commands": ["mkdir -p out", "echo hi > out/r.txt"]}`})
	runUpload(t, api.NewClient(d.socket), dir)
	list := decode[BuildList](t, d.do(t, http.MethodGet, "/v1/builds", nil))
	if got := artifactPaths(list.Items[0].Artifacts); !slices.Equal(got, []string{"out/r.txt"}) {
		t.Fatalf("artifacts %v", got)
	}
	if _, err := os.Stat(filepath.Join(dir, "out")); err == nil {
		t.Fatal("the build must run on the daemon copy, not in the client directory")
	}
}

func TestArtifactsOfLastBuilds(t *testing.T) {
	for keep, wantKept := range map[int][]bool{0: {false, false, true}, 2: {false, true, true}} {
		d := startDaemon(t, func(cfg *Config) { cfg.Artifacts.KeepBuilds = keep })
		dir := d.workspace(t, `{"label": "a", "artifacts": ["out.txt"], "commands": ["date +%s%N > out.txt"]}`)
		other := d.workspace(t, `{"label": "a", "artifacts": ["out.txt"], "commands": ["echo other > out.txt"]}`)
		otherBuild := d.create(t, other)
		d.events(t, otherBuild.ID)
		var ids []string
		for range 3 {
			build := d.create(t, dir)
			d.events(t, build.ID)
			ids = append(ids, build.ID)
		}
		client := api.NewClient(d.socket)
		for i, id := range ids {
			artifacts, err := client.Artifacts(t.Context(), id)
			if err != nil {
				t.Fatal(err)
			}
			if kept := len(artifacts) == 1; kept != wantKept[i] {
				t.Errorf("keepBuilds %d, build %d: artifacts %v, want kept %v", keep, i, artifacts, wantKept[i])
			}
			err = client.DownloadArtifact(t.Context(), id, "out.txt", io.Discard)
			if (err == nil) != wantKept[i] {
				t.Errorf("keepBuilds %d, build %d: download %v", keep, i, err)
			}
		}
		if artifacts, _ := client.Artifacts(t.Context(), otherBuild.ID); len(artifacts) != 1 {
			t.Errorf("keepBuilds %d: the build of another workspace lost its artifacts", keep)
		}
	}
}

func TestGlob(t *testing.T) {
	fsys := fstest.MapFS{
		"app/dist/a.txt":       {},
		"app/dist/x/y/b.txt":   {},
		"app/dist/x/c.bin":     {},
		"app/other/d.txt":      {},
		"app/dist/x/y/z/e.txt": {},
	}
	for pattern, want := range map[string][]string{
		"app/dist/**/*.txt": {"app/dist/a.txt", "app/dist/x/y/b.txt", "app/dist/x/y/z/e.txt"},
		"app/**":            {"app/dist/a.txt", "app/dist/x/c.bin", "app/dist/x/y/b.txt", "app/dist/x/y/z/e.txt", "app/other/d.txt"},
		"app/**/y/*.txt":    {"app/dist/x/y/b.txt"},
		"**/d.txt":          {"app/other/d.txt"},
		"app/none/**":       nil,
		"app/dist/*.txt":    {"app/dist/a.txt"},
	} {
		got, err := glob(fsys, pattern)
		slices.Sort(got)
		if err != nil || !slices.Equal(got, want) {
			t.Errorf("%s: got %v, %v, want %v", pattern, got, err, want)
		}
	}
	if _, err := glob(fsys, "app/**/[x"); err == nil {
		t.Error("a bad pattern must be an error")
	}
}
