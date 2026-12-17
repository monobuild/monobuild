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
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/monobuild/monobuild"
	"github.com/monobuild/monobuild/api"
	"github.com/monobuild/monobuild/internal/version"
)

func (s *Server) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/daemon", s.getDaemon)
	mux.HandleFunc("GET /v1/builds", s.listBuilds)
	mux.HandleFunc("POST /v1/builds", s.createBuild)
	mux.HandleFunc("GET /v1/builds/{id}", s.getBuild)
	mux.HandleFunc("DELETE /v1/builds/{id}", s.cancelBuild)
	mux.HandleFunc("GET /v1/builds/{id}/events", s.streamEvents)
	mux.HandleFunc("PUT /v1/blobs/{sha256}", s.putBlob)
	mux.HandleFunc("GET /v1/builds/{id}/artifacts", s.listArtifacts)
	mux.HandleFunc("GET /v1/builds/{id}/artifacts/{path...}", s.getArtifact)
	mux.HandleFunc("GET /v1/watches", s.listWatches)
	mux.HandleFunc("POST /v1/watches", s.createWatch)
	mux.HandleFunc("GET /v1/watches/{id}", s.getWatch)
	mux.HandleFunc("DELETE /v1/watches/{id}", s.deleteWatch)
	return mux
}

func (s *Server) getDaemon(w http.ResponseWriter, _ *http.Request) {
	info := Info{Version: s.version, WebURL: s.webURL, RemoteURL: s.remoteURL, Labels: monobuild.HostLabels(s.cfg.Labels...), MaxBuilds: s.cfg.MaxBuilds}
	if len(s.workers) > 0 { // the workers check the labels; a client must not refuse a build for the labels of this host
		info.Labels, info.Coordinator = nil, true
	}
	s.mu.Lock()
	info.TailscaleURL = s.tailscaleURL // set later: the Tailscale listener starts in the background
	for _, b := range s.builds {
		switch b.snapshot().Status {
		case StatusRunning:
			info.Running++
		case StatusQueued:
			info.Queued++
		}
	}
	s.mu.Unlock()
	writeJSON(w, http.StatusOK, "application/json", info)
}

// maxRequestBytes limits the JSON of a new build; the file list of an upload workspace is the large part.
// A variable for the tests only.
var maxRequestBytes int64 = 32 << 20

func (s *Server) createBuild(w http.ResponseWriter, r *http.Request) {
	if !s.allow(w, r, RoleBuild, "create builds") {
		return
	}
	request, ok := s.decodeBuildRequest(w, r)
	if !ok {
		return
	}
	client, remote := clientName(r.Context())
	var mb *monobuild.MonoBuild
	var files []File
	var err error
	switch request.Workspace.Type {
	case WorkspaceLocalPath:
		if remote {
			writeProblem(w, r, http.StatusUnprocessableEntity, "WORKSPACE_TYPE_NOT_ALLOWED",
				"a remote client cannot build a directory on the daemon machine; it must upload its workspace", nil)
			return
		}
		path, ok := s.localPath(w, r, request.Workspace.Path)
		if !ok {
			return
		}
		request.Workspace.Path = path
		mb, err = s.newMonoBuild(path, request)
	case WorkspaceUpload:
		if missing := s.uploads.missing(request.Workspace.Files); len(missing) > 0 {
			writeJSON(w, http.StatusConflict, "application/problem+json", Problem{
				Type: "about:blank", Title: http.StatusText(http.StatusConflict), Status: http.StatusConflict, Instance: r.URL.Path,
				Detail: fmt.Sprintf("upload %d blobs with PUT /v1/blobs/{sha256}, then send the build again", len(missing)),
				Code:   "BLOBS_MISSING", Missing: missing,
			})
			return
		}
		mb, err = s.uploadGraph(request)
		files, request.Workspace.Files = request.Workspace.Files, nil
	}
	var unmet *monobuild.UnmetError
	if errors.As(err, &unmet) {
		writeProblem(w, r, http.StatusUnprocessableEntity, "UNMET_REQUIREMENTS", err.Error()+"; set skipUnmet to skip them", nil)
		return
	}
	if errors.Is(err, errNoWorkers) {
		writeProblem(w, r, http.StatusServiceUnavailable, "WORKERS_UNAVAILABLE", err.Error(), nil)
		return
	}
	if err != nil {
		writeProblem(w, r, http.StatusUnprocessableEntity, "INVALID_BUILD", err.Error(), nil)
		return
	}
	b, err := s.start(request, client, files, mb, nil)
	if errors.Is(err, errShuttingDown) {
		writeProblem(w, r, http.StatusServiceUnavailable, "SHUTTING_DOWN", err.Error(), nil)
		return
	}
	info := b.snapshot()
	w.Header().Set("Location", "/v1/builds/"+info.ID)
	writeJSON(w, http.StatusCreated, "application/json", info)
}

// decodeBuildRequest checks the client version and reads a valid build request; it writes the problem and returns false otherwise
func (s *Server) decodeBuildRequest(w http.ResponseWriter, r *http.Request) (BuildRequest, bool) {
	var request BuildRequest
	if v := r.Header.Get(ClientVersionHeader); v == "" || !version.Compatible(v, s.version) {
		writeProblem(w, r, http.StatusBadRequest, "CLIENT_VERSION_INCOMPATIBLE", fmt.Sprintf(
			"the daemon has version %s and accepts builds only from a client with the same major version; the header %s has %q", s.version, ClientVersionHeader, v), nil)
		return request, false
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxRequestBytes))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&request); err != nil {
		if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
			writeProblem(w, r, http.StatusRequestEntityTooLarge, "REQUEST_TOO_LARGE", "the request is larger than "+api.FormatBytes(maxRequestBytes), nil)
			return request, false
		}
		writeProblem(w, r, http.StatusBadRequest, "INVALID_REQUEST", err.Error(), nil)
		return request, false
	}
	if invalid := validate(request); len(invalid) > 0 {
		writeProblem(w, r, http.StatusUnprocessableEntity, "VALIDATION_FAILED", "the request has invalid fields", invalid)
		return request, false
	}
	return request, true
}

// localPath returns the path without symbolic links if it is inside an allowed root; it writes the problem and returns false otherwise
func (s *Server) localPath(w http.ResponseWriter, r *http.Request, path string) (string, bool) {
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		writeProblem(w, r, http.StatusUnprocessableEntity, "VALIDATION_FAILED", "the request has invalid fields",
			map[string]FieldError{"workspace.path": {Value: path, Error: err.Error()}})
		return "", false
	}
	if err := s.allowed(resolved); err != nil {
		writeProblem(w, r, http.StatusForbidden, "PATH_NOT_ALLOWED", err.Error(), nil)
		return "", false
	}
	return resolved, true
}

// validate checks the fields that do not need the file system
func validate(request BuildRequest) map[string]FieldError {
	invalid := make(map[string]FieldError)
	switch request.Workspace.Type {
	case WorkspaceLocalPath:
		if !filepath.IsAbs(request.Workspace.Path) {
			invalid["workspace.path"] = FieldError{Value: request.Workspace.Path, Error: "must be an absolute path"}
		}
		if len(request.Workspace.Files) > 0 {
			invalid["workspace.files"] = FieldError{Value: len(request.Workspace.Files), Error: "must be empty for " + WorkspaceLocalPath}
		}
	case WorkspaceUpload:
		if request.Workspace.Path == "" {
			invalid["workspace.path"] = FieldError{Value: "", Error: "must not be empty"}
		}
		if len(request.Workspace.Files) == 0 {
			invalid["workspace.files"] = FieldError{Value: 0, Error: "must not be empty"}
		}
		seen := make(map[string]bool, len(request.Workspace.Files))
		for i, f := range request.Workspace.Files {
			field := fmt.Sprintf("workspace.files[%d]", i)
			// paths come from another machine: only plain relative paths inside the workspace
			if !fs.ValidPath(f.Path) || f.Path == "." || !filepath.IsLocal(filepath.FromSlash(f.Path)) || seen[f.Path] {
				invalid[field+".path"] = FieldError{Value: f.Path, Error: "must be a unique relative path with slashes, without . or .. elements"}
			}
			seen[f.Path] = true
			switch {
			case f.Link != "" && (f.SHA256 != "" || f.Executable):
				invalid[field] = FieldError{Value: f.Path, Error: "a link has no sha256 and is not executable"}
			case f.Link != "" && path.Base(f.Path) == cmp.Or(request.MarkerName, monobuild.DefaultMarkerName):
				invalid[field+".link"] = FieldError{Value: f.Link, Error: "a marker file must be a regular file"}
			case f.Link == "" && !validHash(f.SHA256):
				invalid[field+".sha256"] = FieldError{Value: f.SHA256, Error: "must be 64 lowercase hex digits"}
			}
		}
		if _, refused := api.CheckLinks(request.Workspace.Files); len(refused) > 0 {
			invalid["workspace.files"] = FieldError{Value: refused[0].Path, Error: fmt.Sprintf("%d entries are links that can resolve outside the workspace, "+
				"or are below a link; a link target must be relative, with .. elements only at its start", len(refused))}

		}
	default:
		invalid["workspace.type"] = FieldError{Value: request.Workspace.Type, Error: "must be " + WorkspaceLocalPath + " or " + WorkspaceUpload}
	}
	if request.SkipDependencies && request.Limit == "" {
		invalid["skipDependencies"] = FieldError{Value: true, Error: "needs limit"}
	}
	for key := range request.Secrets {
		if !envName.MatchString(key) {
			invalid["secrets"] = FieldError{Value: key, Error: "a name must have only letters, digits and _, and must not start with a digit"}
		}
	}
	return invalid
}

// validHash reports whether h is a lowercase hex SHA-256
func validHash(h string) bool {
	b, err := hex.DecodeString(h)
	return err == nil && len(b) == sha256.Size && h == strings.ToLower(h)
}

// uploadGraph loads the build graph from the marker files of an upload; the build syncs all files when it starts
func (s *Server) uploadGraph(request BuildRequest) (*monobuild.MonoBuild, error) {
	dir, err := os.MkdirTemp(filepath.Join(s.uploads.dir, "tmp"), "markers")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	name := cmp.Or(request.MarkerName, monobuild.DefaultMarkerName)
	for _, f := range request.Workspace.Files {
		if path.Base(f.Path) != name {
			continue
		}
		content, err := os.ReadFile(s.uploads.blobPath(f.SHA256))
		if err != nil {
			return nil, err
		}
		target := filepath.Join(dir, filepath.FromSlash(f.Path))
		if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
			return nil, err
		}
		if err := os.WriteFile(target, content, 0o600); err != nil {
			return nil, err
		}
	}
	return s.newMonoBuild(dir, request)
}

// putBlob stores the content of one file of an upload workspace
func writeTooLarge(w http.ResponseWriter, r *http.Request, limit int64) {
	writeProblem(w, r, http.StatusRequestEntityTooLarge, "FILE_TOO_LARGE", "the file is larger than uploads.maxFileBytes ("+api.FormatBytes(limit)+")", nil)
}

func (s *Server) putBlob(w http.ResponseWriter, r *http.Request) {
	if !s.allow(w, r, RoleBuild, "upload content") {
		return
	}
	hash := r.PathValue("sha256")
	if !validHash(hash) {
		writeProblem(w, r, http.StatusUnprocessableEntity, "VALIDATION_FAILED", "the request has invalid fields",
			map[string]FieldError{"sha256": {Value: hash, Error: "must be 64 lowercase hex digits"}})
		return
	}
	limit := s.cfg.Uploads.MaxFileBytes
	if r.ContentLength > limit {
		writeTooLarge(w, r, limit)
		return
	}
	created, err := s.uploads.put(hash, http.MaxBytesReader(w, r.Body, limit))
	_, tooLarge := errors.AsType[*http.MaxBytesError](err)
	switch {
	case tooLarge:
		writeTooLarge(w, r, limit)
	case errors.Is(err, errUploadsFull):
		writeProblem(w, r, http.StatusInsufficientStorage, "UPLOADS_FULL",
			"the uploads of the daemon reached uploads.maxBytes ("+api.FormatBytes(s.cfg.Uploads.MaxBytes)+"); unused content is removed after uploads.days", nil)
	case errors.Is(err, errHashMismatch):
		writeProblem(w, r, http.StatusUnprocessableEntity, "HASH_MISMATCH", "the content does not match the hash in the path; did the file change?", nil)
	case err != nil:
		s.log.Error("blob", "hash", hash, "err", err)
		writeProblem(w, r, http.StatusInternalServerError, "STORAGE_FAILED", "the daemon could not store the blob", nil)
	case created:
		w.WriteHeader(http.StatusCreated)
	default:
		w.WriteHeader(http.StatusNoContent)
	}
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
				invalid["status"] = FieldError{Value: v, Error: "must be a comma separated list of queued, running, succeeded, failed, cancelled, superseded"}
			}
		}
	}
	for name, target := range map[string]*time.Time{"since": &query.since, "before": &query.before} {
		if v := values.Get(name); v != "" {
			t, err := time.Parse(time.RFC3339Nano, v)
			if err != nil {
				invalid[name] = FieldError{Value: v, Error: "must be an RFC 3339 time"}
			}
			*target = t
		}
	}
	if v := values.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > maxPageSize {
			invalid["limit"] = FieldError{Value: v, Error: fmt.Sprintf("must be a number from 1 to %d", maxPageSize)}
		}
		query.limit = n
	}
	return query, invalid
}

// page returns the builds that match the query, newest first
func (s *Server) page(query listQuery) BuildList {
	builds := s.matching(query)
	list := BuildList{Items: builds}
	if len(builds) > query.limit {
		list.Items = builds[:query.limit]
		list.NextBefore = list.Items[query.limit-1].CreatedAt.Format(time.RFC3339Nano)
	}
	return list
}

// matching returns the builds in memory and in the history that match the query, newest first, without the limit
func (s *Server) matching(query listQuery) []Build {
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
			s.log.Error("history", "err", err)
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
	return builds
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
	if name, _ := clientName(r.Context()); b.info.Client != name || !s.can(r, RoleBuild) { // b.info.Client never changes
		if !s.allow(w, r, RoleAdmin, "cancel the builds of other clients") {
			return
		}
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
	if info := b.snapshot(); configuration != "" && configurationOf(&info, configuration) == nil {
		writeProblem(w, r, http.StatusUnprocessableEntity, "VALIDATION_FAILED", "the query has invalid parameters",
			map[string]FieldError{"configuration": {Value: configuration, Error: "is not a configuration of the build"}})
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
