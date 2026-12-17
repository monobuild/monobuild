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
	"crypto/rand"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/monobuild/monobuild/scm"
)

// watch builds the new commits of a directory until cancel ends it
type watch struct {
	cancel context.CancelFunc
	info   Watch // guarded by Server.mu
}

// socketOnly refuses a watch request of a remote client: a watch builds a directory on the daemon machine
func socketOnly(w http.ResponseWriter, r *http.Request) bool {
	if _, remote := clientName(r.Context()); remote {
		writeProblem(w, r, http.StatusForbidden, "WATCH_NOT_ALLOWED", "only a client on the socket can use watches: a watch builds a directory on the daemon machine", nil)
		return false
	}
	return true
}

// createWatch starts a watch for a localPath workspace; it replaces the watch of the same directory
func (s *Server) createWatch(w http.ResponseWriter, r *http.Request) {
	if !socketOnly(w, r) {
		return
	}
	request, ok := s.decodeBuildRequest(w, r)
	if !ok {
		return
	}
	if request.Workspace.Type != WorkspaceLocalPath {
		writeProblem(w, r, http.StatusUnprocessableEntity, "VALIDATION_FAILED", "the request has invalid fields",
			map[string]FieldError{"workspace.type": {Value: request.Workspace.Type, Error: "must be " + WorkspaceLocalPath}})
		return
	}
	if len(request.Secrets) > 0 { // a watch keeps its request in memory and in each build
		writeProblem(w, r, http.StatusUnprocessableEntity, "VALIDATION_FAILED", "the request has invalid fields",
			map[string]FieldError{"secrets": {Value: len(request.Secrets), Error: "a watch cannot have secrets"}})
		return
	}
	path, ok := s.localPath(w, r, request.Workspace.Path)
	if !ok {
		return
	}
	request.Workspace.Path = path

	ctx, cancel := context.WithCancel(s.ctx)
	wt := &watch{cancel: cancel, info: Watch{ID: rand.Text(), BuildRequest: request, CreatedAt: time.Now().UTC()}}
	head, err := scm.Watch(ctx, path, s.cfg.Watch.Interval, func(commit string) { s.buildCommit(ctx, wt, commit) },
		func(err error) { s.log.Warn("watch: cannot read HEAD", "path", path, "error", err) })
	if err != nil {
		cancel()
		writeProblem(w, r, http.StatusUnprocessableEntity, "NOT_A_GIT_REPOSITORY", err.Error(), nil)
		return
	}
	wt.info.Commit = head

	s.mu.Lock()
	status := http.StatusCreated
	for id, old := range s.watches {
		if old.info.Workspace.Path == path {
			old.cancel()
			delete(s.watches, id)
			status = http.StatusOK
		}
	}
	s.watches[wt.info.ID] = wt
	info := wt.info
	s.mu.Unlock()
	s.log.Info("watch started", "path", path, "commit", head)
	w.Header().Set("Location", "/v1/watches/"+info.ID)
	writeJSON(w, status, "application/json", info)
}

// buildCommit starts the build of a new commit in a clean checkout and records the result on the watch
func (s *Server) buildCommit(ctx context.Context, wt *watch, commit string) {
	s.mu.Lock()
	request := wt.info.BuildRequest
	wt.info.Commit = commit
	s.mu.Unlock()
	request.Workspace.Type, request.Workspace.Commit = WorkspaceCommit, commit

	var b *build
	dir, remove, err := scm.Checkout(ctx, request.Workspace.Path, commit)
	if err == nil {
		mb, graphErr := s.newMonoBuild(dir, request)
		if err = graphErr; err == nil {
			b, err = s.start(request, "", nil, mb, &checkout{dir: dir, remove: remove})
		}
		if err != nil {
			remove()
		}
	}
	if ctx.Err() != nil { // the watch ended during the checkout
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err != nil {
		wt.info.Error = fmt.Sprintf("commit %s: %v", commit, err)
		s.log.Warn("watch: no build for a new commit", "path", request.Workspace.Path, "commit", commit, "error", err)
		return
	}
	wt.info.Error, wt.info.LastBuild = "", b.info.ID
}

func (s *Server) listWatches(w http.ResponseWriter, r *http.Request) {
	if !socketOnly(w, r) {
		return
	}
	s.mu.Lock()
	list := WatchList{Items: make([]Watch, 0, len(s.watches))}
	for _, wt := range s.watches {
		list.Items = append(list.Items, wt.info)
	}
	s.mu.Unlock()
	slices.SortFunc(list.Items, func(a, b Watch) int { return strings.Compare(a.Workspace.Path, b.Workspace.Path) })
	writeJSON(w, http.StatusOK, "application/json", list)
}

func (s *Server) getWatch(w http.ResponseWriter, r *http.Request) {
	if !socketOnly(w, r) {
		return
	}
	s.mu.Lock()
	wt, ok := s.watches[r.PathValue("id")]
	var info Watch
	if ok {
		info = wt.info
	}
	s.mu.Unlock()
	if !ok {
		writeProblem(w, r, http.StatusNotFound, "WATCH_NOT_FOUND", "no watch with id "+r.PathValue("id"), nil)
		return
	}
	writeJSON(w, http.StatusOK, "application/json", info)
}

// deleteWatch ends a watch; builds that it started go on
func (s *Server) deleteWatch(w http.ResponseWriter, r *http.Request) {
	if !socketOnly(w, r) {
		return
	}
	s.mu.Lock()
	wt, ok := s.watches[r.PathValue("id")]
	if ok {
		wt.cancel()
		delete(s.watches, r.PathValue("id"))
	}
	s.mu.Unlock()
	if !ok {
		writeProblem(w, r, http.StatusNotFound, "WATCH_NOT_FOUND", "no watch with id "+r.PathValue("id"), nil)
		return
	}
	s.log.Info("watch stopped", "path", wt.info.Workspace.Path)
	w.WriteHeader(http.StatusNoContent)
}
