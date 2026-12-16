package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/monobuild/monobuild/api"
)

const slowMarker = `{"label": "a", "commands": ["sleep 0.5", "echo hello"]}`

func (d *testDaemon) waitStatus(t *testing.T, id string, want Status) {
	t.Helper()
	for range 500 {
		if decode[Build](t, d.do(t, http.MethodGet, "/v1/builds/"+id, nil)).Status == want {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("build %s did not reach %s", id, want)
}

func (d *testDaemon) createWith(t *testing.T, request BuildRequest) Build {
	t.Helper()
	resp := d.do(t, http.MethodPost, "/v1/builds", request)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("got status %d", resp.StatusCode)
	}
	return decode[Build](t, resp)
}

// waitEvent reads the event stream of a build until an event of the type arrives
func (d *testDaemon) waitEvent(t *testing.T, id, eventType string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "http://daemon/v1/builds/"+id+"/events", nil)
	resp, err := d.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	decoder := json.NewDecoder(resp.Body)
	for {
		var e Event
		if err := decoder.Decode(&e); err != nil {
			t.Fatalf("no %s event: %v", eventType, err)
		}
		if e.Type == eventType {
			return
		}
	}
}

func lastEvent(events []Event) Event { return events[len(events)-1] }

func TestQueueSupersedes(t *testing.T) {
	d, web := startWeb(t)
	dir := d.workspace(t, slowMarker)
	running := d.create(t, dir)
	d.waitStatus(t, running.ID, StatusRunning)
	older, newer := d.create(t, dir), d.create(t, dir)

	if last := lastEvent(d.events(t, older.ID)); last.Status != StatusSuperseded || last.SupersededBy != newer.ID {
		t.Fatalf("older build ended with %+v", last)
	}
	got := decode[Build](t, d.do(t, http.MethodGet, "/v1/builds/"+older.ID, nil))
	if got.StartedAt != nil || got.SupersededBy != newer.ID || got.Stages[0].Configurations[0].Status != ConfigurationNotRun {
		t.Fatalf("older build %+v", got)
	}
	for _, id := range []string{running.ID, newer.ID} {
		if last := lastEvent(d.events(t, id)); last.Status != StatusSucceeded {
			t.Fatalf("build %s ended with %+v", id, last)
		}
	}
	if _, body := webBody(t, web+"/builds/"+older.ID); !strings.Contains(body, `<a href="/builds/`+newer.ID+`"`) {
		t.Fatalf("page has no link to the newer build:\n%s", body)
	}
}

func TestQueueKeepsOtherOptions(t *testing.T) {
	d := startDaemon(t, nil)
	dir := d.workspace(t, slowMarker)
	running := d.create(t, dir)
	d.waitStatus(t, running.ID, StatusRunning)
	full := d.create(t, dir)
	limited := d.createWith(t, BuildRequest{Workspace: Workspace{Type: WorkspaceLocalPath, Path: dir}, Limit: "a"})
	for _, id := range []string{full.ID, limited.ID} {
		if last := lastEvent(d.events(t, id)); last.Status != StatusSucceeded {
			t.Fatalf("build %s ended with %+v", id, last)
		}
	}
}

func TestQueueRunAll(t *testing.T) {
	d := startDaemon(t, func(cfg *Config) { cfg.Queue.RunAll = true })
	dir := d.workspace(t, `{"label": "a", "commands": ["sleep 0.2"]}`)
	running := d.create(t, dir)
	d.waitStatus(t, running.ID, StatusRunning)
	for _, b := range []Build{d.create(t, dir), d.create(t, dir)} {
		if last := lastEvent(d.events(t, b.ID)); last.Status != StatusSucceeded {
			t.Fatalf("build %s ended with %+v", b.ID, last)
		}
	}
}

// A build that has the workspace but waits for a slot is queued too
func TestQueueSupersedesWhileWaitingForSlot(t *testing.T) {
	d := startDaemon(t, func(cfg *Config) { cfg.MaxBuilds = 1 })
	running := d.create(t, d.workspace(t, slowMarker))
	d.waitStatus(t, running.ID, StatusRunning)
	dir := d.workspace(t, `{"label": "b"}`)
	older := d.create(t, dir)
	d.waitEvent(t, older.ID, EventQueued)
	newer := d.create(t, dir)
	if last := lastEvent(d.events(t, older.ID)); last.Status != StatusSuperseded {
		t.Fatalf("older build ended with %+v", last)
	}
	if last := lastEvent(d.events(t, newer.ID)); last.Status != StatusSucceeded {
		t.Fatalf("newer build ended with %+v", last)
	}
}

func TestClientFollowsSupersedingBuild(t *testing.T) {
	d := startDaemon(t, nil)
	dir := d.workspace(t, slowMarker)
	running := d.create(t, dir)
	d.waitStatus(t, running.ID, StatusRunning)

	var stdout, stderr bytes.Buffer
	result := make(chan error, 1)
	go func() { result <- api.NewClient(d.socket).Run(context.Background(), request(dir), &stdout, &stderr) }()
	for len(decode[BuildList](t, d.do(t, http.MethodGet, "/v1/builds?status=queued", nil)).Items) == 0 {
		time.Sleep(10 * time.Millisecond)
	}
	newer := d.create(t, dir)
	if err := <-result; err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(stderr.String(), "replaced by the newer build "+newer.ID) || stdout.String() != "hello\n" {
		t.Fatalf("stdout %q, stderr %q", stdout.String(), stderr.String())
	}
}
