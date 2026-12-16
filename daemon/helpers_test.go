package daemon

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// testVersion is the version of the test daemons; "test" has no number and matches each client version
var testVersion = "test"

// testDaemon is a running server with a client for its socket
type testDaemon struct {
	root   string // root is the allowed root for workspaces
	client *http.Client
	stop   func() error
	socket string
}

// startDaemon runs a server in the background; the socket directory is short because socket paths have a length limit
func startDaemon(t *testing.T, change func(*Config)) *testDaemon {
	t.Helper()
	dir, err := os.MkdirTemp("", "mbd")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	cfg := Config{
		Socket:         filepath.Join(dir, "d.sock"),
		MaxBuilds:      2,
		MaxOutputBytes: 2 << 20,
		AllowedRoots:   []string{t.TempDir()},
		Environment:    map[string]string{"MB_CFG": "cfgval"},
		Mise:           MiseConfig{Disabled: true},
		History:        HistoryConfig{Days: 7, Directory: filepath.Join(dir, "history")},
		Uploads:        UploadsConfig{Days: 30, Directory: filepath.Join(dir, "uploads"), MaxFileBytes: 1 << 20, MaxBytes: 1 << 30},
		Artifacts:      ArtifactsConfig{MaxBytes: 100 << 20},
	}
	if change != nil {
		change(&cfg)
	}

	ctx, cancel := context.WithCancel(context.Background())
	served := make(chan error, 1)
	go func() { served <- New(cfg, testVersion).Serve(ctx) }()
	d := &testDaemon{
		root:   cfg.AllowedRoots[0],
		socket: cfg.Socket,
		client: &http.Client{Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", cfg.Socket)
		}}},
	}
	stopped := false
	d.stop = func() error {
		if stopped {
			return nil
		}
		stopped = true
		cancel()
		return <-served
	}
	t.Cleanup(func() { _ = d.stop() })
	for range 100 { // wait until the socket accepts connections
		if conn, err := net.Dial("unix", cfg.Socket); err == nil {
			_ = conn.Close()
			return d
		}
		select {
		case err := <-served:
			stopped = true
			t.Fatalf("daemon stopped: %v", err)
		default:
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("daemon did not start")
	return nil
}

// workspace writes a marker with the commands into a new directory below the allowed root
func (d *testDaemon) workspace(t *testing.T, marker string) string {
	t.Helper()
	dir, err := os.MkdirTemp(d.root, "ws")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".MONOBUILD"), []byte(marker), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func (d *testDaemon) do(t *testing.T, method, path string, body any) *http.Response {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			t.Fatal(err)
		}
	}
	req, err := http.NewRequest(method, "http://daemon"+path, &buf)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set(ClientVersionHeader, "test")
	resp, err := d.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = resp.Body.Close() })
	return resp
}

// create starts a build in dir and returns it; it fails the test if the status is not 201
func (d *testDaemon) create(t *testing.T, dir string) Build {
	t.Helper()
	resp := d.do(t, http.MethodPost, "/v1/builds", BuildRequest{Workspace: Workspace{Type: WorkspaceLocalPath, Path: dir}})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("got status %d: %+v", resp.StatusCode, decode[Problem](t, resp))
	}
	return decode[Build](t, resp)
}

// events reads the event stream of a build until it ends
func (d *testDaemon) events(t *testing.T, id string) []Event {
	t.Helper()
	resp := d.do(t, http.MethodGet, "/v1/builds/"+id+"/events", nil)
	var events []Event
	scanner := bufio.NewScanner(resp.Body)
	for scanner.Scan() {
		var e Event
		if err := json.Unmarshal(scanner.Bytes(), &e); err != nil {
			t.Fatal(err)
		}
		events = append(events, e)
	}
	return events
}

func decode[T any](t *testing.T, resp *http.Response) T {
	t.Helper()
	var v T
	if err := json.NewDecoder(resp.Body).Decode(&v); err != nil {
		t.Fatal(err)
	}
	return v
}

// output joins the data of the output events of a stream
func output(events []Event, stream string) string {
	var s string
	for _, e := range events {
		if e.Type == EventOutput && e.Stream == stream {
			s += e.Data
		}
	}
	return s
}

// find returns the first event of the type, or a zero event
func find(events []Event, eventType string) Event {
	for _, e := range events {
		if e.Type == eventType {
			return e
		}
	}
	return Event{}
}
