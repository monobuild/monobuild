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
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

func (s *Server) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/daemon", s.getDaemon)
	mux.HandleFunc("GET /v1/builds", s.listBuilds)
	mux.HandleFunc("POST /v1/builds", s.createBuild)
	mux.HandleFunc("GET /v1/builds/{id}", s.getBuild)
	mux.HandleFunc("DELETE /v1/builds/{id}", s.cancelBuild)
	mux.HandleFunc("GET /v1/builds/{id}/events", s.streamEvents)
	return mux
}

func (s *Server) getDaemon(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, "application/json", Info{Version: s.version, WebURL: s.webURL, RemoteURL: s.remoteURL})
}

func (s *Server) createBuild(w http.ResponseWriter, r *http.Request) {
	var request BuildRequest
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&request); err != nil {
		writeProblem(w, r, http.StatusBadRequest, "INVALID_REQUEST", err.Error(), nil)
		return
	}
	if invalid := validate(request); len(invalid) > 0 {
		writeProblem(w, r, http.StatusUnprocessableEntity, "VALIDATION_FAILED", "the request has invalid fields", invalid)
		return
	}
	if _, remote := clientName(r.Context()); remote && request.Workspace.Type == WorkspaceLocalPath {
		writeProblem(w, r, http.StatusUnprocessableEntity, "WORKSPACE_TYPE_NOT_ALLOWED",
			"a remote client cannot build a directory on the daemon machine; it must upload its workspace", nil)
		return
	}
	path, err := filepath.EvalSymlinks(request.Workspace.Path)
	if err != nil {
		writeProblem(w, r, http.StatusUnprocessableEntity, "VALIDATION_FAILED", "the request has invalid fields",
			map[string]FieldError{"workspace.path": {request.Workspace.Path, err.Error()}})
		return
	}
	if err := s.allowed(path); err != nil {
		writeProblem(w, r, http.StatusForbidden, "PATH_NOT_ALLOWED", err.Error(), nil)
		return
	}
	request.Workspace.Path = path
	mb, err := newMonoBuild(path, request)
	if err != nil {
		writeProblem(w, r, http.StatusUnprocessableEntity, "INVALID_BUILD", err.Error(), nil)
		return
	}
	b, err := s.start(request, mb)
	if errors.Is(err, errShuttingDown) {
		writeProblem(w, r, http.StatusServiceUnavailable, "SHUTTING_DOWN", err.Error(), nil)
		return
	}
	info := b.snapshot()
	w.Header().Set("Location", "/v1/builds/"+info.ID)
	writeJSON(w, http.StatusCreated, "application/json", info)
}

// validate checks the fields that do not need the file system
func validate(request BuildRequest) map[string]FieldError {
	invalid := make(map[string]FieldError)
	if request.Workspace.Type != WorkspaceLocalPath {
		invalid["workspace.type"] = FieldError{request.Workspace.Type, "must be " + WorkspaceLocalPath}
	}
	if !filepath.IsAbs(request.Workspace.Path) {
		invalid["workspace.path"] = FieldError{request.Workspace.Path, "must be an absolute path"}
	}
	return invalid
}

const (
	defaultPageSize = 50
	maxPageSize     = 500
)

// listBuilds returns builds newest first; query: status (comma separated), since, before (RFC 3339), limit
func (s *Server) listBuilds(w http.ResponseWriter, r *http.Request) {
	query, invalid := parseListQuery(r.URL.Query())
	if len(invalid) > 0 {
		writeProblem(w, r, http.StatusUnprocessableEntity, "VALIDATION_FAILED", "the query has invalid parameters", invalid)
		return
	}
	writeJSON(w, http.StatusOK, "application/json", s.page(query))
}

// listQuery is the parsed query of the build collection
type listQuery struct {
	statuses      []Status
	since, before time.Time
	limit         int
}

func parseListQuery(values url.Values) (listQuery, map[string]FieldError) {
	query := listQuery{limit: defaultPageSize}
	invalid := make(map[string]FieldError)
	if v := values.Get("status"); v != "" {
		for status := range strings.SplitSeq(v, ",") {
			switch Status(status) {
			case StatusQueued, StatusRunning, StatusSucceeded, StatusFailed, StatusCancelled, StatusSuperseded:
				query.statuses = append(query.statuses, Status(status))
			default:
				invalid["status"] = FieldError{v, "must be a comma separated list of queued, running, succeeded, failed, cancelled, superseded"}
			}
		}
	}
	for name, target := range map[string]*time.Time{"since": &query.since, "before": &query.before} {
		if v := values.Get(name); v != "" {
			t, err := time.Parse(time.RFC3339Nano, v)
			if err != nil {
				invalid[name] = FieldError{v, "must be an RFC 3339 time"}
			}
			*target = t
		}
	}
	if v := values.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > maxPageSize {
			invalid["limit"] = FieldError{v, fmt.Sprintf("must be a number from 1 to %d", maxPageSize)}
		}
		query.limit = n
	}
	return query, invalid
}

// page returns the builds that match the query, newest first
func (s *Server) page(query listQuery) BuildList {
	s.mu.Lock()
	builds := make([]Build, 0, len(s.builds))
	inMemory := make(map[string]bool, len(s.builds))
	for id, b := range s.builds {
		builds = append(builds, b.snapshot())
		inMemory[id] = true
	}
	s.mu.Unlock()
	if s.store != nil {
		stored, err := s.store.list()
		if err != nil {
			s.log.Errorf("history: %v", err)
		}
		for _, info := range stored {
			if !inMemory[info.ID] {
				builds = append(builds, info)
			}
		}
	}

	builds = slices.DeleteFunc(builds, func(b Build) bool {
		return (len(query.statuses) > 0 && !slices.Contains(query.statuses, b.Status)) ||
			(!query.since.IsZero() && b.CreatedAt.Before(query.since)) ||
			(!query.before.IsZero() && !b.CreatedAt.Before(query.before))
	})
	slices.SortFunc(builds, func(a, b Build) int { return b.CreatedAt.Compare(a.CreatedAt) })

	list := BuildList{Items: builds}
	if len(builds) > query.limit {
		list.Items = builds[:query.limit]
		list.NextBefore = list.Items[query.limit-1].CreatedAt.Format(time.RFC3339Nano)
	}
	return list
}

// lookup returns the build of the path id or writes a 404 problem
func (s *Server) lookup(w http.ResponseWriter, r *http.Request) *build {
	b := s.find(r.PathValue("id"))
	if b == nil {
		writeProblem(w, r, http.StatusNotFound, "BUILD_NOT_FOUND", "no build with id "+r.PathValue("id"), nil)
	}
	return b
}

func (s *Server) getBuild(w http.ResponseWriter, r *http.Request) {
	if b := s.lookup(w, r); b != nil {
		writeJSON(w, http.StatusOK, "application/json", b.snapshot())
	}
}

// cancelBuild cancels a queued or running build; the build stops in the background
func (s *Server) cancelBuild(w http.ResponseWriter, r *http.Request) {
	b := s.lookup(w, r)
	if b == nil {
		return
	}
	if b.done() {
		writeProblem(w, r, http.StatusConflict, "BUILD_FINISHED", "the build is already finished", nil)
		return
	}
	b.cancel()
	writeJSON(w, http.StatusAccepted, "application/json", b.snapshot())
}

// streamEvents writes the events of the build as NDJSON until the build is finished.
// The query parameter configuration limits the stream to the events of one configuration.
func (s *Server) streamEvents(w http.ResponseWriter, r *http.Request) {
	b := s.lookup(w, r)
	if b == nil {
		return
	}
	configuration := r.URL.Query().Get("configuration")
	if info := b.snapshot(); configuration != "" && info.configuration(configuration) == nil {
		writeProblem(w, r, http.StatusUnprocessableEntity, "VALIDATION_FAILED", "the query has invalid parameters",
			map[string]FieldError{"configuration": {configuration, "is not a configuration of the build"}})
		return
	}
	w.Header().Set("Content-Type", "application/x-ndjson")
	encoder := json.NewEncoder(w)
	controller := http.NewResponseController(w)
	for i := 0; ; {
		events, finished, changed := b.since(i)
		for _, event := range events {
			if configuration != "" && event.Configuration != configuration {
				continue
			}
			if err := encoder.Encode(event); err != nil {
				return
			}
		}
		i += len(events)
		if err := controller.Flush(); err != nil || finished {
			return
		}
		select {
		case <-changed:
		case <-r.Context().Done():
			return
		}
	}
}

func writeProblem(w http.ResponseWriter, r *http.Request, status int, code, detail string, validation map[string]FieldError) {
	writeJSON(w, status, "application/problem+json", Problem{
		Type:       "about:blank",
		Title:      http.StatusText(status),
		Status:     status,
		Detail:     detail,
		Instance:   r.URL.Path,
		Code:       code,
		Validation: validation,
	})
}

func writeJSON(w http.ResponseWriter, status int, contentType string, body any) {
	w.Header().Set("Content-Type", contentType)
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}
