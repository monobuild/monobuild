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
	"net/http"
	"path/filepath"
)

func (s *Server) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/daemon", s.getDaemon)
	mux.HandleFunc("POST /v1/builds", s.createBuild)
	mux.HandleFunc("GET /v1/builds/{id}", s.getBuild)
	mux.HandleFunc("DELETE /v1/builds/{id}", s.cancelBuild)
	mux.HandleFunc("GET /v1/builds/{id}/events", s.streamEvents)
	return mux
}

func (s *Server) getDaemon(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, "application/json", Info{Version: s.version})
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

// lookup returns the build of the path id or writes a 404 problem
func (s *Server) lookup(w http.ResponseWriter, r *http.Request) *build {
	s.mu.Lock()
	b := s.builds[r.PathValue("id")]
	s.mu.Unlock()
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

// streamEvents writes all events of the build as NDJSON until the build is finished
func (s *Server) streamEvents(w http.ResponseWriter, r *http.Request) {
	b := s.lookup(w, r)
	if b == nil {
		return
	}
	w.Header().Set("Content-Type", "application/x-ndjson")
	encoder := json.NewEncoder(w)
	controller := http.NewResponseController(w)
	for i := 0; ; {
		events, finished, changed := b.since(i)
		for _, event := range events {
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
