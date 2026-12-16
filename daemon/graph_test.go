package daemon

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// repo writes one marker per sub directory into a new workspace
func (d *testDaemon) repo(t *testing.T, markers map[string]string) string {
	t.Helper()
	dir := d.workspace(t, `{"label": "root"}`)
	for name, marker := range markers {
		sub := filepath.Join(dir, name)
		if err := os.Mkdir(sub, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(sub, ".MONOBUILD"), []byte(marker), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func (d *testDaemon) get(t *testing.T, id string) Build {
	t.Helper()
	return decode[Build](t, d.do(t, http.MethodGet, "/v1/builds/"+id, nil))
}

func TestGraph(t *testing.T) {
	d := startDaemon(t, nil)
	dir := d.repo(t, map[string]string{
		"a": `{"label": "a", "commands": ["true"]}`,
		"b": `{"label": "b", "dependencies": ["a"], "commands": ["exit 2"]}`,
		"c": `{"label": "c", "dependencies": ["b"]}`,
		"x": `{"label": "x"}`,
	})
	resp := d.do(t, http.MethodPost, "/v1/builds", BuildRequest{Workspace: Workspace{Type: WorkspaceLocalPath, Path: dir}, Limit: "c"})
	build := decode[Build](t, resp)
	d.events(t, build.ID)

	got := d.get(t, build.ID)
	want := map[string]ConfigurationStatus{"a": ConfigurationSucceeded, "root": ConfigurationSkipped, "x": ConfigurationSkipped, "b": ConfigurationFailed, "c": ConfigurationNotRun}
	labels := []string{}
	for _, stage := range got.Stages {
		for _, c := range stage.Configurations {
			labels = append(labels, stage.Label+":"+c.Label)
			if c.Status != want[c.Label] {
				t.Errorf("%s: status %s, want %s", c.Label, c.Status, want[c.Label])
			}
		}
	}
	if strings.Join(labels, " ") != "Stage 0:a Stage 0:root Stage 0:x Stage 1:b Stage 2:c" {
		t.Fatalf("graph %v", labels)
	}
	b := configurationOf(&got, "b")
	if b.Error == "" || b.StartedAt == nil || b.FinishedAt == nil || b.Dependencies[0] != "a" {
		t.Fatalf("b %+v", b)
	}
}

func TestOutputPerConfiguration(t *testing.T) {
	d := startDaemon(t, nil)
	dir := d.repo(t, map[string]string{
		"a": `{"label": "a", "parallel": true, "commands": ["echo from-a"]}`,
		"b": `{"label": "b", "parallel": true, "commands": ["echo from-b"]}`,
	})
	build := d.create(t, dir)
	d.events(t, build.ID)
	resp := d.do(t, http.MethodGet, "/v1/builds/"+build.ID+"/events?configuration=a", nil)
	var events []Event
	for _, line := range strings.Split(strings.TrimSpace(readAll(t, resp)), "\n") {
		events = append(events, decodeLine(t, line))
	}
	if got := output(events, "stdout"); got != "from-a\n" {
		t.Fatalf("output of a %q", got)
	}
	for _, e := range events {
		if e.Configuration != "a" {
			t.Fatalf("event of another configuration: %+v", e)
		}
	}
}

func TestOutputLimit(t *testing.T) {
	d := startDaemon(t, func(cfg *Config) { cfg.MaxOutputBytes = 10 })
	build := d.create(t, d.workspace(t, `{"label": "a", "commands": ["echo 0123456789abcdef", "echo more"]}`))
	events := d.events(t, build.ID)
	if got := output(events, "stdout"); got != "0123456789" {
		t.Fatalf("output %q", got)
	}
	info := d.get(t, build.ID)
	if find(events, EventOutputTruncated).Configuration != "a" || !configurationOf(&info, "a").OutputTruncated {
		t.Fatal("truncation not reported")
	}
}

func TestUnknownConfigurationFilter(t *testing.T) {
	d := startDaemon(t, nil)
	build := d.create(t, d.workspace(t, `{"label": "a"}`))
	resp := d.do(t, http.MethodGet, "/v1/builds/"+build.ID+"/events?configuration=nope", nil)
	if resp.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("got %d", resp.StatusCode)
	}
}
