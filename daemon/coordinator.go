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
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/monobuild/monobuild"
	"github.com/monobuild/monobuild/api"
	"github.com/monobuild/monobuild/internal/version"
)

// workerTimeout limits the wait for the answer of a worker to GET /v1/daemon
const workerTimeout = 10 * time.Second

// errNoWorkers is the error of a build on a coordinator when no worker answers
var errNoWorkers = errors.New("no worker answers with a compatible version")

// worker is a daemon that runs the configurations of the builds of this daemon, the coordinator
type worker struct {
	address string
	client  *api.Client
	// assigned counts the jobs that this daemon chose the worker for and that the worker does not report yet
	assigned atomic.Int32
}

// available is a worker that answered, with its state
type available struct {
	*worker
	info Info
}

// load is the number of builds that would wait on the worker before a new one; negative if slots are free
func (a available) load() int {
	return a.info.Running + a.info.Queued + int(a.assigned.Load()) - a.info.MaxBuilds
}

// openWorkers creates the clients of the workers; it reads their token files
func (s *Server) openWorkers() error {
	for i, e := range s.cfg.Workers {
		client, address, err := e.Connect("")
		if err != nil {
			return fmt.Errorf("workers[%d]: %w", i, err)
		}
		s.workers = append(s.workers, &worker{address: address, client: client})
	}
	return nil
}

// availableWorkers asks all workers at the same time; it leaves out a worker that does not answer, has an
// incompatible version or is a coordinator, so that a build cannot go around in a circle
func (s *Server) availableWorkers(ctx context.Context) []available {
	result := make([]available, len(s.workers))
	var wg sync.WaitGroup
	for i, w := range s.workers {
		wg.Go(func() {
			ctx, cancel := context.WithTimeout(ctx, workerTimeout)
			defer cancel()
			info, err := w.client.Info(ctx)
			switch {
			case err != nil:
				s.log.Warn("worker", "address", w.address, "err", err)
			case !version.Compatible(s.version, info.Version) || info.Coordinator:
				s.log.Warn("worker refused", "address", w.address, "version", info.Version, "coordinator", info.Coordinator)
			default:
				result[i] = available{w, info}
			}
		})
	}
	wg.Wait()
	return slices.DeleteFunc(result, func(a available) bool { return a.worker == nil })
}

// workerHosts returns the label sets of the workers that answer, for the requirements of a build graph
func (s *Server) workerHosts() ([][]string, error) {
	var hosts [][]string
	for _, a := range s.availableWorkers(context.Background()) {
		hosts = append(hosts, a.info.Labels)
	}
	if len(hosts) == 0 {
		return nil, errNoWorkers
	}
	return hosts, nil
}

// dispatch is the state of one build on a coordinator
type dispatch struct {
	s       *Server
	b       *build
	mb      *monobuild.MonoBuild
	secrets map[string]string

	source     sync.Once
	files      []File            // files are the files of the workspace, without the artifacts
	paths      map[string]string // paths maps the hashes of files to the files on this machine
	skipped    []string          // skipped are the files that are not uploaded, with the reason
	sourceErr  error
	mu         sync.Mutex
	placements map[string]string // placements maps configurations to the address of their worker
}

// runOnWorkers runs the build: each configuration on a worker with its labels
func (s *Server) runOnWorkers(ctx context.Context, b *build, mb *monobuild.MonoBuild) error {
	env, values, err := s.secretsFor(b)
	if err != nil {
		return err
	}
	b.setSecrets(values) // the workers mask the values too, but a message of a worker can still show one
	d := &dispatch{s: s, b: b, mb: mb, secrets: make(map[string]string), placements: make(map[string]string)}
	for _, entry := range env {
		key, value, _ := strings.Cut(entry, "=")
		d.secrets[key] = value
	}
	mb.Output = func(c *monobuild.BuildConfiguration) (io.Writer, io.Writer) {
		return streamWriter{b, c.Label, "stdout"}, streamWriter{b, c.Label, "stderr"}
	}
	mb.OnEvent = b.onEvent
	mb.Execute = d.execute
	return mb.RunContext(ctx)
}

// errDropped is the result of a job that the worker did not complete: it stopped, or the connection broke
var errDropped = errors.New("the worker dropped the job")

// execute runs one configuration on a worker; if the worker drops it, it tries one other worker
func (d *dispatch) execute(ctx context.Context, c *monobuild.BuildConfiguration, stdout, stderr io.Writer) error {
	var tried []string
	var err error
	for attempt := 0; attempt < 2; attempt++ {
		w, ok := d.choose(ctx, c, tried)
		if !ok {
			if err == nil {
				err = fmt.Errorf("%s: no worker has all of the labels %s", c, strings.Join(c.Requires, ", "))
			}
			return err
		}
		tried = append(tried, w.address)
		d.b.setWorker(c.Label, w.address)
		err = d.run(ctx, w, c, stdout, stderr)
		if !errors.Is(err, errDropped) || ctx.Err() != nil {
			return err
		}
		fmt.Fprintf(stderr, "monobuild: %v\n", err)
	}
	return err
}

// choose returns the worker for c: it has the labels of c, and of those it ran the most dependencies of c in this
// build, so that their files are there; then the one with the fewest waiting builds, then the first in the configuration
func (d *dispatch) choose(ctx context.Context, c *monobuild.BuildConfiguration, tried []string) (available, bool) {
	candidates := slices.DeleteFunc(d.s.availableWorkers(ctx), func(a available) bool {
		return slices.Contains(tried, a.address) || slices.ContainsFunc(c.Requires, func(label string) bool { return !slices.Contains(a.info.Labels, label) })
	})
	d.mu.Lock()
	affinity := func(a available) int {
		n := 0
		for _, dependency := range c.Dependencies {
			if d.placements[dependency] == a.address {
				n++
			}
		}
		return n
	}
	best := -1
	for i, a := range candidates {
		if best < 0 || affinity(a) > affinity(candidates[best]) || affinity(a) == affinity(candidates[best]) && a.load() < candidates[best].load() {
			best = i
		}
	}
	d.mu.Unlock()
	if best < 0 {
		return available{}, false
	}
	candidates[best].assigned.Add(1)
	return candidates[best], true
}

// run sends c to the worker, writes its output and keeps its artifacts
func (d *dispatch) run(ctx context.Context, w available, c *monobuild.BuildConfiguration, stdout, stderr io.Writer) error {
	created := false
	defer func() {
		if !created {
			w.assigned.Add(-1)
		}
	}()
	request, paths, err := d.request(c, w.address, stderr)
	if err != nil {
		return err
	}
	job, err := d.create(ctx, w, request, paths)
	if err != nil {
		return err
	}
	created = true
	w.assigned.Add(-1) // the worker reports the job now
	fmt.Fprintf(stderr, "monobuild: worker %s runs it as build %s\n", w.address, job.ID)
	stop := context.AfterFunc(ctx, func() { _ = w.client.Cancel(context.Background(), job.ID) })
	defer stop()

	var finished *Event
	err = w.client.Events(context.Background(), job.ID, func(e Event) error {
		switch {
		case e.Type == EventOutput && e.Configuration == c.Label:
			out := stdout
			if e.Stream == "stderr" {
				out = stderr
			}
			_, err := io.WriteString(out, e.Data)
			return err
		case e.Type == EventFinished:
			finished = &e
		}
		return nil
	})
	switch {
	case err != nil || finished == nil:
		_ = w.client.Cancel(context.Background(), job.ID) // it may still run; the next worker gets the job
		return fmt.Errorf("%w: worker %s, build %s: %v", errDropped, w.address, job.ID, cmpErr(err, "the event stream ended early"))
	case finished.Status == StatusSucceeded:
		d.keepArtifacts(ctx, w, job.ID, c.Label, stderr)
		d.mu.Lock()
		d.placements[c.Label] = w.address
		d.mu.Unlock()
		return nil
	case finished.Status == StatusCancelled && ctx.Err() == nil: // the worker stopped
		return fmt.Errorf("%w: worker %s cancelled build %s", errDropped, w.address, job.ID)
	case finished.Status == StatusCancelled:
		return ctx.Err()
	}
	return fmt.Errorf("worker %s, build %s: %s", w.address, job.ID, finished.Error)
}

// cmpErr returns the message of err, or text if err is nil
func cmpErr(err error, text string) string {
	if err != nil {
		return err.Error()
	}
	return text
}

// create starts the job on the worker; it uploads the files that the worker misses
func (d *dispatch) create(ctx context.Context, w available, request BuildRequest, paths map[string]string) (Build, error) {
	job, err := w.client.Create(ctx, request)
	if problem, ok := errors.AsType[*Problem](err); ok && problem.Code == "BLOBS_MISSING" {
		for _, hash := range problem.Missing {
			path, err := d.blobPath(ctx, hash, paths)
			if err == nil {
				err = w.client.PutFile(hash, path)
			}
			if err != nil {
				return job, fmt.Errorf("%w: upload to worker %s: %v", errDropped, w.address, err)
			}
		}
		job, err = w.client.Create(ctx, request)
	}
	if _, ok := errors.AsType[*Problem](err); err != nil && !ok {
		return job, fmt.Errorf("%w: worker %s: %v", errDropped, w.address, err)
	}
	return job, err
}
