package daemon

import (
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/monobuild/monobuild/api"
)

// startCoordinator starts a daemon with the workers at the sockets
func startCoordinator(t *testing.T, change func(*Config), sockets ...string) *testDaemon {
	t.Helper()
	return startDaemon(t, func(cfg *Config) {
		for _, socket := range sockets {
			cfg.Workers = append(cfg.Workers, api.Endpoint{Address: socket})
		}
		if change != nil {
			change(cfg)
		}
	})
}

func TestCoordinator(t *testing.T) {
	a := startDaemon(t, func(cfg *Config) { cfg.Labels, cfg.MaxBuilds = []string{"alpha", "only-a"}, 1 })
	b := startDaemon(t, func(cfg *Config) { cfg.Labels, cfg.MaxBuilds = []string{"alpha", "beta"}, 3 }) // b has more free slots
	secrets := writeSecrets(t, "TOKEN="+secretValue+"\n", 0o600)
	var dir string
	d := startCoordinator(t, func(cfg *Config) {
		dir = filepath.Join(cfg.AllowedRoots[0], "ws")
		cfg.Secrets = []SecretsConfig{{Path: dir, File: secrets}}
	}, a.socket, b.socket)
	writeFiles(t, dir, map[string]string{
		"lib/.MONOBUILD": `{"label": "lib", "requires": ["only-a"], "artifacts": ["out/**"], "commands": ["mkdir -p out/deep", "echo lib > out/deep/lib.txt", "echo cfg=$MB_CFG"]}`,
		// same can run on both; it runs where lib ran, although b has more free slots
		"same/.MONOBUILD": `{"label": "same", "dependencies": ["lib"], "requires": ["alpha"], "commands": ["test -f ../lib/out/deep/lib.txt"]}`,
		"app/.MONOBUILD":  `{"label": "app", "dependencies": ["lib"], "requires": ["beta"], "artifacts": ["app.txt"], "commands": ["cat ../lib/out/deep/lib.txt > app.txt", "echo token=$TOKEN"]}`,
	})

	info := decode[Info](t, d.do(t, http.MethodGet, "/v1/daemon", nil))
	if !info.Coordinator || info.Labels != nil {
		t.Fatalf("info %+v", info)
	}
	build := d.create(t, dir)
	events := d.events(t, build.ID)
	if last := events[len(events)-1]; last.Status != StatusSucceeded {
		t.Fatalf("build ended with %+v, stderr %q", last, output(events, "stderr"))
	}
	if stdout := output(events, "stdout"); !strings.Contains(stdout, "cfg=cfgval") || !strings.Contains(stdout, "token=***") {
		t.Fatalf("stdout %q: the worker environment and the masked secret", stdout)
	}
	build = decode[Build](t, d.do(t, http.MethodGet, "/v1/builds/"+build.ID, nil))
	for label, want := range map[string]string{"lib": a.socket, "same": a.socket, "app": b.socket} {
		if c := configurationOf(&build, label); c.Worker != want || c.Status != ConfigurationSucceeded {
			t.Errorf("%s: %+v, want worker %s", label, c, want)
		}
	}
	if got := artifactPaths(build.Artifacts); !slices.Equal(got, []string{"app/app.txt", "lib/out/deep/lib.txt"}) {
		t.Fatalf("artifacts %v", got)
	}

	writeFiles(t, dir, map[string]string{"x/.MONOBUILD": `{"label": "x", "requires": ["gamma"]}`})
	resp := d.do(t, http.MethodPost, "/v1/builds", BuildRequest{Workspace: Workspace{Type: WorkspaceLocalPath, Path: dir}})
	if problem := decode[Problem](t, resp); problem.Code != "UNMET_REQUIREMENTS" || !strings.Contains(problem.Detail, "no host has all of the labels gamma") {
		t.Fatalf("got %+v", problem)
	}
}

// dropper is a worker that answers GET /v1/daemon and drops each other request
func dropper(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "mbw")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	socket := filepath.Join(dir, "w.sock")
	ln, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/daemon" {
			writeJSON(w, http.StatusOK, "application/json", Info{Version: testVersion, Labels: []string{"os:" + runtime.GOOS, "alpha"}, MaxBuilds: 10})
			return
		}
		conn, _, _ := http.NewResponseController(w).Hijack()
		_ = conn.Close()
	})}
	go func() { _ = server.Serve(ln) }()
	t.Cleanup(func() { _ = server.Close() })
	return socket
}

func TestCoordinatorRetriesDroppedJob(t *testing.T) {
	worker := startDaemon(t, func(cfg *Config) { cfg.Labels = []string{"alpha"} })
	d := startCoordinator(t, nil, dropper(t), worker.socket) // the dropper has more free slots, so it gets the job first
	dir := d.workspace(t, `{"label": "a", "requires": ["alpha"], "commands": ["echo done"]}`)
	events := d.events(t, d.create(t, dir).ID)
	if last := events[len(events)-1]; last.Status != StatusSucceeded {
		t.Fatalf("build ended with %+v, stderr %q", last, output(events, "stderr"))
	}
	if stderr := output(events, "stderr"); !strings.Contains(stderr, "dropped the job") || output(events, "stdout") != "done\n" {
		t.Fatalf("stderr %q, stdout %q", stderr, output(events, "stdout"))
	}
}

func TestCoordinatorWithoutWorkers(t *testing.T) {
	d := startCoordinator(t, nil, filepath.Join(t.TempDir(), "none.sock"))
	dir := d.workspace(t, `{"label": "a"}`)
	resp := d.do(t, http.MethodPost, "/v1/builds", BuildRequest{Workspace: Workspace{Type: WorkspaceLocalPath, Path: dir}})
	if problem := decode[Problem](t, resp); resp.StatusCode != http.StatusServiceUnavailable || problem.Code != "WORKERS_UNAVAILABLE" {
		t.Fatalf("status %d, %+v", resp.StatusCode, problem)
	}
}

func TestLoadConfigExpandsTLSFiles(t *testing.T) {
	cfg, err := LoadConfig(writeConfig(t, `{"remote": {"listen": ":7780", "tlsCert": "~/c.pem", "tlsKey": "~/k.pem", "tokens": [{"name": "a", "sha256": "`+strings.Repeat("0", 64)+`"}]}}`))
	if err != nil || strings.HasPrefix(cfg.Remote.TLSCert, "~") || strings.HasPrefix(cfg.Remote.TLSKey, "~") {
		t.Fatalf("got %q %q, %v", cfg.Remote.TLSCert, cfg.Remote.TLSKey, err)
	}
}

func TestLoadConfigWorkers(t *testing.T) {
	for content, want := range map[string]string{
		`{"workers": [{"address": ""}]}`:                                       "address must be set",
		`{"workers": [{"address": "https://w:7780"}]}`:                         "needs tokenFile",
		`{"workers": [{"address": "/w.sock"}], "history": {"disabled": true}}`: "need the history",
	} {
		if _, err := LoadConfig(writeConfig(t, content)); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: want %q, got %v", content, want, err)
		}
	}
}

func TestCoordinatorRemoteWorker(t *testing.T) {
	certFile, keyFile, _ := selfSigned(t, t.TempDir())
	token, hash := NewToken()
	worker := startDaemon(t, func(cfg *Config) {
		cfg.Remote = RemoteConfig{Listen: "127.0.0.1:0", TLSCert: certFile, TLSKey: keyFile, Tokens: []TokenConfig{{Name: "coordinator", SHA256: hash}}}
	})
	info := decode[Info](t, worker.do(t, http.MethodGet, "/v1/daemon", nil))
	tokenFile := filepath.Join(t.TempDir(), "worker.token")
	if err := os.WriteFile(tokenFile, []byte(token+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	d := startDaemon(t, func(cfg *Config) {
		cfg.Workers = []api.Endpoint{{Address: info.RemoteURL, CA: certFile, TokenFile: tokenFile}}
	})
	build := d.create(t, d.workspace(t, `{"label": "a", "commands": ["echo remote"]}`))
	events := d.events(t, build.ID)
	if last := events[len(events)-1]; last.Status != StatusSucceeded || !strings.Contains(output(events, "stdout"), "remote") {
		t.Fatalf("build ended with %+v, stderr %q", last, output(events, "stderr"))
	}
	jobs := decode[BuildList](t, worker.do(t, http.MethodGet, "/v1/builds", nil))
	if len(jobs.Items) != 1 || jobs.Items[0].Client != "coordinator" || !jobs.Items[0].SkipDependencies {
		t.Fatalf("jobs on the worker: %+v", jobs.Items)
	}
}

func TestCoordinatorCancel(t *testing.T) {
	worker := startDaemon(t, nil)
	d := startCoordinator(t, nil, worker.socket)
	build := d.create(t, d.workspace(t, `{"label": "a", "commands": ["sleep 30"]}`))
	for {
		jobs := decode[BuildList](t, worker.do(t, http.MethodGet, "/v1/builds?status=running", nil))
		if len(jobs.Items) == 1 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if resp := d.do(t, http.MethodDelete, "/v1/builds/"+build.ID, nil); resp.StatusCode != http.StatusAccepted {
		t.Fatalf("status %d", resp.StatusCode)
	}
	if last := d.events(t, build.ID); last[len(last)-1].Status != StatusCancelled {
		t.Fatalf("coordinator build ended with %+v", last[len(last)-1])
	}
	jobs := decode[BuildList](t, worker.do(t, http.MethodGet, "/v1/builds?status=cancelled", nil))
	if len(jobs.Items) != 1 {
		t.Fatal("the job on the worker must be cancelled")
	}
}
