// Copyright © 2026 Sascha Andres <monobuild@sascha.livingit.de>
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package daemon

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/monobuild/monobuild"
	"github.com/monobuild/monobuild/mise"
	"gocloud.dev/blob"
	"tailscale.com/tsnet"
)

const (
	retention       = 10 * time.Minute // retention is how long a finished build stays available
	shutdownTimeout = 10 * time.Second // shutdownTimeout limits the wait for cancelled builds at shutdown
)

// Server runs builds for clients
type Server struct {
	cfg     Config
	version string
	log     *slog.Logger
	useMise bool
	store   *store // store keeps the history; nil if it is disabled
	webURL  string // webURL is the address of the web UI; empty if it is off
	// remoteURL is the address for remote clients; empty if it is off
	remoteURL    string
	uploads      *uploads          // uploads keeps uploaded workspaces; nil until Serve opens it
	artifacts    *blob.Bucket      // artifacts keeps the artifacts; nil without history
	pruneMu      sync.Mutex        // pruneMu allows one removal of old artifacts at a time
	tokens       map[string]string // tokens maps token hashes to names; set with the remote listener
	sessions     *sessions         // sessions are the web UI logins on the remote and the Tailscale listener
	oidc         *oidcProvider     // oidc is the OpenID Connect login of the web UI; nil without web.oidc
	tailscale    *tsnet.Server     // tailscale is the node of the Tailscale listener; nil without it
	tailscaleURL string            // tailscaleURL is the web UI on the tailnet; set with the Tailscale listener
	roles        map[string]string // roles maps token names to roles; set with the remote listener
	workers      []*worker         // workers run the configurations; empty: this daemon runs them

	ctx     context.Context // ctx is the parent of all builds; cancelled at shutdown
	running sync.WaitGroup  // running counts the build goroutines
	slots   chan struct{}   // slots limits the builds that run at the same time

	mu           sync.Mutex
	builds       map[string]*build
	seq          uint64 // seq counts the created builds; it orders builds in the queue
	workspaces   map[string]*workspace
	watches      map[string]*watch // watches are the running watches by id; in memory only
	shuttingDown bool
}

// workspace allows one build at a time in a base directory
type workspace struct {
	token  chan struct{}
	holder string                  // holder is the id of the build that has the token; guarded by Server.mu
	queued map[buildOptions]*build // queued is the newest queued build per options; guarded by Server.mu
}

// buildOptions are the request fields that must be equal for a new build to replace a queued one
type buildOptions struct {
	limit, markerName                    string
	disableParallelism, skipDependencies bool
}

func optionsOf(r BuildRequest) buildOptions {
	return buildOptions{limit: r.Limit, markerName: r.MarkerName, disableParallelism: r.DisableParallelism, skipDependencies: r.SkipDependencies}
}

// workspaceLocked returns the queue state of a workspace path; the caller holds s.mu
func (s *Server) workspaceLocked(path string) *workspace {
	ws, ok := s.workspaces[path]
	if !ok {
		ws = &workspace{token: make(chan struct{}, 1), queued: make(map[buildOptions]*build)}
		s.workspaces[path] = ws
	}
	return ws
}

// New returns a server for the configuration; version is reported to clients
func New(cfg Config, version string) *Server {
	return &Server{
		cfg:        cfg,
		version:    version,
		log:        slog.With("package", "daemon"),
		slots:      make(chan struct{}, cfg.MaxBuilds),
		builds:     make(map[string]*build),
		workspaces: make(map[string]*workspace),
		watches:    make(map[string]*watch),
	}
}

// Serve listens on the socket until ctx is cancelled, then cancels the builds and waits for them
func (s *Server) Serve(ctx context.Context) error {
	if !s.cfg.Mise.Disabled {
		_, err := mise.New(s.cfg.Mise.Path)
		switch {
		case err == nil:
			s.useMise = true
		case s.cfg.Mise.Path == "" && errors.Is(err, exec.ErrNotFound):
			s.log.Info("mise is not installed, tools are not installed")
		default:
			return err
		}
	}

	if !s.cfg.History.Disabled {
		if err := s.openStore(ctx); err != nil {
			return err
		}
	}
	if err := s.openArtifacts(ctx); err != nil {
		return err
	}
	if s.artifacts != nil {
		defer s.artifacts.Close()
	}

	if err := s.openWorkers(); err != nil {
		return err
	}
	uploads, err := newUploads(s.cfg.Uploads.Directory, s.cfg.Uploads.Days, s.cfg.Uploads.MaxBytes)
	if err != nil {
		return err
	}
	s.uploads = uploads
	s.every(ctx, pruneInterval, func() {
		if err := s.uploads.prune(time.Now()); err != nil {
			s.log.Error("uploads", "err", err)
		}
	})

	ln, err := listen(s.cfg.Socket)
	if err != nil {
		return err
	}
	s.log.Info("listening", "socket", s.cfg.Socket)

	buildCtx, cancelBuilds := context.WithCancel(context.Background())
	defer cancelBuilds()
	s.ctx = buildCtx

	s.sessions = newSessions()
	if s.cfg.Web.OIDC != nil {
		if s.oidc, err = newOIDCProvider(ctx, *s.cfg.Web.OIDC); err != nil {
			_ = ln.Close()
			return err
		}
	}
	servers := []*http.Server{{Handler: s.routes(), ReadHeaderTimeout: 10 * time.Second}}
	listeners := []net.Listener{ln}
	for _, open := range []func() (*http.Server, net.Listener, error){s.listenWeb, s.listenRemote} {
		srv, l, err := open()
		if err != nil {
			for _, l := range listeners {
				_ = l.Close()
			}
			return err
		}
		if srv != nil {
			servers, listeners = append(servers, srv), append(listeners, l)
		}
	}

	served := make(chan error, len(servers)+1)
	for i, srv := range servers {
		go func() { served <- srv.Serve(listeners[i]) }()
	}
	var tailnet *http.Server
	if s.cfg.Web.Tailscale.Enabled {
		go func() { // in the background: without state, Up waits until someone opens the login URL
			srv, l, err := s.listenTailscale(ctx)
			if err != nil {
				served <- err
				return
			}
			s.mu.Lock()
			if s.shuttingDown {
				s.mu.Unlock()
				_ = l.Close()
				return
			}
			tailnet = srv
			s.mu.Unlock()
			served <- srv.Serve(l)
		}()
	}
	defer func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.tailscale != nil {
			_ = s.tailscale.Close()
		}
	}()
	select {
	case err := <-served:
		if ctx.Err() == nil {
			return err
		}
	case <-ctx.Done():
	}

	s.mu.Lock()
	s.shuttingDown = true
	if tailnet != nil {
		servers = append(servers, tailnet)
	}
	s.mu.Unlock()
	cancelBuilds()
	waitCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	go func() { s.running.Wait(); cancel() }()
	<-waitCtx.Done()
	if errors.Is(waitCtx.Err(), context.DeadlineExceeded) {
		s.log.Warn("builds did not stop in time")
	}
	shutdownCtx, cancelShutdown := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancelShutdown()
	var errs []error
	for _, srv := range servers {
		errs = append(errs, srv.Shutdown(shutdownCtx))
	}
	return errors.Join(errs...)
}

// pruneInterval is how often old builds are deleted from the history
const pruneInterval = time.Hour

// openStore opens the history, marks builds of a stopped daemon as failed and deletes old builds until ctx is done
// every runs f now and then at each interval until ctx ends
func (s *Server) every(ctx context.Context, interval time.Duration, f func()) {
	f()
	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				f()
			case <-ctx.Done():
				return
			}
		}
	}()
}

func (s *Server) openStore(ctx context.Context) error {
	st, err := newStore(s.cfg.History.Directory, s.cfg.History.Days)
	if err != nil {
		return err
	}
	if err := st.recover(time.Now().UTC()); err != nil {
		s.log.Error("history", "err", err)
	}
	prune := func() {
		removed, err := st.prune(time.Now().UTC())
		if err != nil {
			s.log.Error("history", "err", err)
		}
		s.removeArtifacts(removed)
	}
	s.every(ctx, pruneInterval, prune)
	s.store = st
	return nil
}

// find returns a build from memory or from the history; nil if there is none
func (s *Server) find(id string) *build {
	s.mu.Lock()
	b := s.builds[id]
	s.mu.Unlock()
	if b != nil || s.store == nil {
		return b
	}
	info, events, err := s.store.load(id)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			s.log.Error("history", "err", err)
		}
		return nil
	}
	return storedBuild(info, events)
}

// listen creates the socket with mode 0600 in a directory with mode 0700 and removes a stale socket
func listen(path string) (net.Listener, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	if conn, err := net.Dial("unix", path); err == nil {
		_ = conn.Close()
		return nil, fmt.Errorf("a daemon already listens on %s", path)
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	ln, err := net.Listen("unix", path)
	if err != nil {
		return nil, err
	}
	if err := os.Chmod(path, 0o600); err != nil {
		_ = ln.Close()
		return nil, err
	}
	return ln, nil
}

// checkout is the clean copy of a commit that a WorkspaceCommit build runs in
type checkout struct {
	dir    string // dir is the folder in the copy that matches the watched directory
	remove func() // remove deletes the copy
}

// start registers the build and runs it in the background; files are the files of an upload workspace, which the
// build resource omits; co is the copy of a WorkspaceCommit build, which the build removes when it ends, else nil
func (s *Server) start(request BuildRequest, client string, files []File, mb *monobuild.MonoBuild, co *checkout) (*build, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.shuttingDown {
		return nil, errShuttingDown
	}
	secrets := request.Secrets
	request.Secrets = nil // newBuild stores the request
	b := newBuild(s.ctx, request, client, stagesOf(mb.Stages()), s.cfg.MaxOutputBytes, s.store)
	b.files, b.secrets = files, secrets
	b.dir = request.Workspace.Path
	if co != nil {
		b.dir, b.cleanup = co.dir, co.remove
	}
	s.seq++
	b.seq = s.seq
	s.builds[b.info.ID] = b
	s.running.Add(1)
	go s.run(b, mb)
	return b, nil
}

var errShuttingDown = errors.New("the daemon is shutting down")

// run waits for the workspace and a slot, runs the build and removes it after the retention time
func (s *Server) run(b *build, mb *monobuild.MonoBuild) {
	defer s.running.Done()
	if b.cleanup != nil {
		defer b.cleanup()
	}
	defer func() { time.AfterFunc(retention, func() { s.forget(b.info.ID) }) }()
	defer b.closeLog()
	defer b.cancel()

	ctx := b.ctx
	if s.cfg.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, s.cfg.Timeout)
		defer cancel()
	}

	release, err := s.acquire(ctx, b)
	if !s.leaveQueue(b) && err == nil {
		release() // a newer build replaced b while it took the last token
		err = context.Canceled
	}
	if err != nil {
		b.finish(err)
		return
	}
	defer release()

	if b.info.Workspace.Type == WorkspaceUpload && len(s.workers) == 0 { // the graph came from the markers; now the files are needed
		if mb, err = s.syncUpload(b); err != nil {
			b.finish(err)
			return
		}
	}

	stdin, err := os.Open(os.DevNull)
	if err != nil {
		b.finish(err)
		return
	}
	defer stdin.Close()

	b.start()
	if len(s.workers) > 0 {
		err = s.runOnWorkers(ctx, b, mb)
		s.pruneArtifacts(b.snapshot())
		b.finish(err)
		return
	}
	mb.Stdin = stdin
	mb.Output = func(c *monobuild.BuildConfiguration) (io.Writer, io.Writer) {
		return streamWriter{b, c.Label, "stdout"}, streamWriter{b, c.Label, "stderr"}
	}
	collect := make(map[string]*monobuild.BuildConfiguration)
	for _, stage := range mb.Stages() {
		for _, c := range stage.Configurations {
			if len(c.Artifacts) > 0 {
				collect[c.Label] = c
			}
		}
	}
	workspace := b.dir // the base directory that newMonoBuild got
	if b.info.Workspace.Type == WorkspaceUpload {
		workspace = s.uploads.workspaceDir(b.queueKey())
	}
	mb.OnEvent = func(e monobuild.Event) {
		b.onEvent(e)
		if c := collect[e.Configuration]; c != nil && e.Type == monobuild.EventConfigurationFinished && e.Err == nil {
			s.collectArtifacts(ctx, b, workspace, c) // before the next stage, which could change the files
		}
	}
	secretEnv, secretValues, err := s.secretsFor(b)
	if err != nil {
		b.finish(err)
		return
	}
	b.setSecrets(secretValues)
	mb.Prepare = s.prepare(b, secretEnv)
	err = mb.RunContext(ctx)
	s.pruneArtifacts(b.snapshot()) // before finish: a client that sees the end sees the remaining artifacts
	b.finish(err)
}

// enqueueLocked registers a build that has to wait; of two waiting builds with the same options,
// the newer one supersedes the older one. The caller holds s.mu.
func (s *Server) enqueueLocked(ws *workspace, b *build) {
	if s.cfg.Queue.RunAll {
		return
	}
	key := optionsOf(b.info.BuildRequest)
	old := ws.queued[key]
	switch {
	case old == nil:
		ws.queued[key] = b
	case old.seq < b.seq:
		old.supersede(b.info.ID)
		ws.queued[key] = b
	default: // the goroutine of the older build b came later
		b.supersede(old.info.ID)
	}
}

// syncUpload writes the uploaded files into the workspace directory and loads the build from there
func (s *Server) syncUpload(b *build) (*monobuild.MonoBuild, error) {
	dir, err := s.uploads.sync(b.queueKey(), b.files)
	if err != nil {
		return nil, fmt.Errorf("sync of the uploaded workspace: %w", err)
	}
	return s.newMonoBuild(dir, b.info.BuildRequest)
}

// leaveQueue removes b from the queue of its workspace; it returns false if a newer build superseded b
func (s *Server) leaveQueue(b *build) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	queued := s.workspaceLocked(b.queueKey()).queued
	if key := optionsOf(b.info.BuildRequest); queued[key] == b {
		delete(queued, key)
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.supersededBy == ""
}

func (s *Server) forget(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.builds, id)
}

// acquire waits until the workspace of the build is free and a slot is free; it reports waiting as queued events.
// The first try and the queue entry are one step under s.mu, so only a build that waits can be superseded.
func (s *Server) acquire(ctx context.Context, b *build) (func(), error) {
	s.mu.Lock()
	ws := s.workspaceLocked(b.queueKey())
	holder := ws.holder
	gotWorkspace := trySend(ws.token)
	gotSlot := gotWorkspace && trySend(s.slots)
	if gotWorkspace {
		ws.holder = b.info.ID
	}
	if !gotSlot {
		s.enqueueLocked(ws, b)
	}
	s.mu.Unlock()

	if !gotWorkspace {
		b.add(Event{Type: EventQueued, WaitingFor: holder}, nil)
		if err := send(ctx, ws.token); err != nil {
			return nil, err
		}
		s.mu.Lock()
		ws.holder = b.info.ID
		s.mu.Unlock()
		gotSlot = trySend(s.slots)
	}
	releaseWorkspace := func() {
		s.mu.Lock()
		ws.holder = ""
		s.mu.Unlock()
		<-ws.token
	}
	if !gotSlot {
		b.add(Event{Type: EventQueued}, nil)
		if err := send(ctx, s.slots); err != nil {
			releaseWorkspace()
			return nil, err
		}
	}
	return func() { <-s.slots; releaseWorkspace() }, nil
}

// trySend puts a token into ch if there is room
func trySend(ch chan struct{}) bool {
	select {
	case ch <- struct{}{}:
		return true
	default:
		return false
	}
}

// send waits until it can put a token into ch or ctx ends
func send(ctx context.Context, ch chan struct{}) error {
	select {
	case ch <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// prepare returns the Prepare hook: CI=true, the configured environment, the secrets, then mise
func (s *Server) prepare(b *build, secrets []string) func(context.Context, *monobuild.BuildConfiguration, []string) ([]string, error) {
	extra := []string{"CI=true"}
	for k, v := range s.cfg.Environment {
		extra = append(extra, k+"="+v)
	}
	if t := b.info.Workspace.Type; t == WorkspaceUpload || t == WorkspaceCommit {
		// an upload is trusted implicitly: the token holder can run any command anyway (see the README);
		// a commit checkout is a new folder each time, a copy of a directory that the user builds anyway
		dir := b.dir
		if t == WorkspaceUpload {
			dir = s.uploads.workspaceDir(b.queueKey())
		}
		if resolved, err := filepath.EvalSymlinks(dir); err == nil {
			dir = resolved
		}
		extra = append(extra, "MISE_TRUSTED_CONFIG_PATHS="+dir)
	}
	extra = append(extra, secrets...) // after the environment: later entries win
	var tools *mise.Tools
	if s.useMise {
		tools, _ = mise.New(s.cfg.Mise.Path) // Serve checked that mise exists
		tools.Output = func(c *monobuild.BuildConfiguration) io.Writer { return streamWriter{b, c.Label, "stderr"} }
		tools.NoColor = true // the output goes to the history and the web UI
	}
	return func(ctx context.Context, configuration *monobuild.BuildConfiguration, env []string) ([]string, error) {
		env = append(slices.Clip(env), extra...)
		if tools == nil {
			return env, nil
		}
		return tools.Prepare(ctx, configuration, env)
	}
}

// newMonoBuild loads the markers of the workspace and calculates the stages for the labels of this host
func (s *Server) newMonoBuild(path string, request BuildRequest) (*monobuild.MonoBuild, error) {
	mb := monobuild.NewMonoBuild(path)
	mb.MarkerName = cmp.Or(request.MarkerName, monobuild.DefaultMarkerName)
	mb.DisableParallelism = request.DisableParallelism
	mb.Labels = monobuild.HostLabels(s.cfg.Labels...)
	mb.SkipUnmet = request.SkipUnmet
	mb.SkipDependencies = request.SkipDependencies
	if len(s.workers) > 0 {
		var err error
		if mb.Hosts, err = s.workerHosts(); err != nil {
			return nil, err
		}
	}
	if err := mb.LoadConfigurations(); err != nil {
		return nil, err
	}
	return mb, mb.Setup(request.Limit)
}

// allowed checks that path, without symbolic links, is inside an allowed root
func (s *Server) allowed(path string) error {
	for _, root := range s.cfg.AllowedRoots {
		root, err := filepath.EvalSymlinks(root)
		if err != nil {
			continue
		}
		if rel, err := filepath.Rel(root, path); err == nil && filepath.IsLocal(rel) {
			return nil
		}
	}
	return fmt.Errorf("%s is not inside an allowed root", path)
}
