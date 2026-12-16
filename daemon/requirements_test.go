package daemon

import (
	"bytes"
	"context"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/monobuild/monobuild/api"
)

// requiresWorkspace has a root that needs the label xcode and a lib without requirements
func requiresWorkspace(t *testing.T, d *testDaemon) string {
	t.Helper()
	dir := d.workspace(t, `{"label": "app", "requires": ["xcode"], "dependencies": ["lib"], "commands": ["echo app"]}`)
	writeFiles(t, dir, map[string]string{"lib/.MONOBUILD": `{"label": "lib", "requires": ["linux-box"], "commands": ["echo lib"]}`})
	return dir
}

func TestRequirementsRefused(t *testing.T) {
	d := startDaemon(t, func(cfg *Config) { cfg.Labels = []string{"linux-box"} })
	info, err := api.NewClient(d.socket).Info(context.Background())
	if err != nil || !slices.Contains(info.Labels, "linux-box") || !slices.ContainsFunc(info.Labels, func(l string) bool { return strings.HasPrefix(l, "os:") }) {
		t.Fatalf("labels %v, %v", info.Labels, err)
	}
	resp := d.do(t, http.MethodPost, "/v1/builds", request(requiresWorkspace(t, d)))
	problem := decode[Problem](t, resp)
	if resp.StatusCode != http.StatusUnprocessableEntity || problem.Code != "UNMET_REQUIREMENTS" || !strings.Contains(problem.Detail, "app: missing labels xcode") {
		t.Fatalf("%d %+v", resp.StatusCode, problem)
	}
}

func TestRequirementsSkipUnmet(t *testing.T) {
	d := startDaemon(t, func(cfg *Config) { cfg.Labels = []string{"linux-box"} })
	r := request(requiresWorkspace(t, d))
	r.SkipUnmet = true
	build := d.createWith(t, r)
	if c := configurationOf(&build, "app"); c == nil || c.Status != ConfigurationUnmet || c.Error != "missing labels xcode" {
		t.Fatalf("graph at create: %+v", c)
	}
	events := d.events(t, build.ID)
	if !slices.ContainsFunc(events, func(e Event) bool {
		return e.Type == EventConfigurationUnmet && e.Configuration == "app" && e.Error == "missing labels xcode"
	}) {
		t.Fatalf("no unmet event: %+v", events)
	}
	done := decode[Build](t, d.do(t, http.MethodGet, "/v1/builds/"+build.ID, nil))
	if done.Status != StatusSucceeded || configurationOf(&done, "lib").Status != ConfigurationSucceeded || configurationOf(&done, "app").Status != ConfigurationUnmet {
		t.Fatalf("final %+v", done)
	}

	var stderr bytes.Buffer // the client names the skipped configuration
	if err := api.NewClient(d.socket).Run(context.Background(), r, &bytes.Buffer{}, &stderr); err != nil || !strings.Contains(stderr.String(), "app skipped: missing labels xcode") {
		t.Fatalf("client: %v %q", err, stderr.String())
	}
}

func TestLoadConfigLabels(t *testing.T) {
	if _, err := LoadConfig(writeConfig(t, `{"labels": ["xcode", " gpu"]}`)); err == nil {
		t.Error("a label with spaces was accepted")
	}
	if cfg, err := LoadConfig(writeConfig(t, `{"labels": ["xcode"]}`)); err != nil || cfg.Labels[0] != "xcode" {
		t.Errorf("%+v, %v", cfg.Labels, err)
	}
}
