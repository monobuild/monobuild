package daemon

import (
	"net/http"
	"os"
	"testing"
	"time"
)

func TestBuildRuns(t *testing.T) {
	d := startDaemon(t, nil)
	dir := d.workspace(t, `{"label": "a", "commands": ["echo \"$CI $MB_CFG $MB_MARKER\"", "echo err >&2"], "environment": {"MB_MARKER": "marker"}}`)
	build := d.create(t, dir)
	events := d.events(t, build.ID)
	if got := output(events, "stdout"); got != "true cfgval marker\n" {
		t.Fatalf("stdout %q", got)
	}
	if got := output(events, "stderr"); got != "err\n" {
		t.Fatalf("stderr %q", got)
	}
	if find(events, EventConfigurationFinished).Configuration != "a" {
		t.Fatalf("no configurationFinished event: %+v", events)
	}
	if last := events[len(events)-1]; last.Type != EventFinished || last.Status != StatusSucceeded {
		t.Fatalf("last event %+v", last)
	}
	if got := decode[Build](t, d.do(t, http.MethodGet, "/v1/builds/"+build.ID, nil)); got.Status != StatusSucceeded || got.FinishedAt == nil {
		t.Fatalf("got %+v", got)
	}
}

func TestMarkerOverridesCI(t *testing.T) {
	d := startDaemon(t, nil)
	build := d.create(t, d.workspace(t, `{"label": "a", "commands": ["echo $CI"], "environment": {"CI": "false"}}`))
	if got := output(d.events(t, build.ID), "stdout"); got != "false\n" {
		t.Fatalf("stdout %q", got)
	}
}

func TestBuildFails(t *testing.T) {
	d := startDaemon(t, nil)
	build := d.create(t, d.workspace(t, `{"label": "a", "commands": ["exit 3"]}`))
	last := d.events(t, build.ID)
	if e := last[len(last)-1]; e.Status != StatusFailed || e.Error == "" {
		t.Fatalf("last event %+v", e)
	}
	resp := d.do(t, http.MethodDelete, "/v1/builds/"+build.ID, nil)
	if resp.StatusCode != http.StatusConflict || decode[Problem](t, resp).Code != "BUILD_FINISHED" {
		t.Fatalf("cancel of finished build: %d", resp.StatusCode)
	}
}

func TestSameWorkspaceWaits(t *testing.T) {
	d := startDaemon(t, nil)
	dir := d.workspace(t, `{"label": "a", "commands": ["sleep 0.5"]}`)
	first, second := d.create(t, dir), d.create(t, dir)
	events := d.events(t, second.ID)
	if queued := find(events, EventQueued); queued.WaitingFor != first.ID {
		t.Fatalf("queued event %+v, want waiting for %s", queued, first.ID)
	}
	got := decode[Build](t, d.do(t, http.MethodGet, "/v1/builds/"+first.ID, nil))
	if got.Status != StatusSucceeded || got.FinishedAt.After(find(events, EventStarted).Time) {
		t.Fatalf("second build started before the first finished: %+v", got)
	}
}

func TestCancelQueuedAndRunning(t *testing.T) {
	d := startDaemon(t, nil)
	dir := d.workspace(t, `{"label": "a", "commands": ["sleep 30"]}`)
	running, queued := d.create(t, dir), d.create(t, dir)
	begin := time.Now()
	for _, build := range []Build{queued, running} {
		if resp := d.do(t, http.MethodDelete, "/v1/builds/"+build.ID, nil); resp.StatusCode != http.StatusAccepted {
			t.Fatalf("cancel: got %d", resp.StatusCode)
		}
		if last := d.events(t, build.ID); last[len(last)-1].Status != StatusCancelled {
			t.Fatalf("last event %+v", last[len(last)-1])
		}
	}
	if time.Since(begin) > 5*time.Second {
		t.Fatal("cancel took too long")
	}
}

func TestTimeout(t *testing.T) {
	d := startDaemon(t, func(cfg *Config) { cfg.Timeout = 100 * time.Millisecond })
	build := d.create(t, d.workspace(t, `{"label": "a", "commands": ["sleep 30"]}`))
	if last := d.events(t, build.ID); last[len(last)-1].Status != StatusFailed {
		t.Fatalf("last event %+v", last[len(last)-1])
	}
}

func TestShutdownCancelsBuilds(t *testing.T) {
	d := startDaemon(t, nil)
	build := d.create(t, d.workspace(t, `{"label": "a", "commands": ["sleep 30"]}`))
	for decode[Build](t, d.do(t, http.MethodGet, "/v1/builds/"+build.ID, nil)).Status != StatusRunning {
		time.Sleep(10 * time.Millisecond)
	}
	begin := time.Now()
	if err := d.stop(); err != nil {
		t.Fatal(err)
	}
	if time.Since(begin) > 5*time.Second {
		t.Fatal("shutdown took too long")
	}
	if _, err := os.Stat(d.socket); !os.IsNotExist(err) {
		t.Fatalf("socket not removed: %v", err)
	}
}
