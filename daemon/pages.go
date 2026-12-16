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
	"bytes"
	"embed"
	"fmt"
	"html/template"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"time"

	"github.com/monobuild/monobuild/api"
)

//go:embed web/templates
var templateFiles embed.FS

// pages are the templates of the web UI
var pages = template.Must(template.New("").Funcs(template.FuncMap{
	"datetime": formatTime,
	"duration": formatDuration,
	"bytes":    api.FormatBytes,
	"artifactBytes": func(artifacts []Artifact) int64 {
		var n int64
		for _, a := range artifacts {
			n += a.Size
		}
		return n
	},
	"query": url.QueryEscape,
	"add":   func(a, b int) int { return a + b },
	"pageLink": func(v overviewView, page int, label string) pageLinkView {
		return pageLinkView{Page: v.Link("/", page), Fragment: v.Link("/fragments/history", page), Label: label}
	},
}).ParseFS(templateFiles, "web/templates/*.html"))

const historyPageSize = 50

// overviewView is the data of the overview page and its fragments
type overviewView struct {
	Running        []Build
	History        []Build  // History is one page of finished builds that match the filter, newest first
	Page, Pages    int      // Page is the shown history page, from 1; Pages is the number of pages, at least 1
	Workspace      string   // Workspace filters the history by workspace path; empty for all
	Status         Status   // Status filters the history by status; empty for all
	Workspaces     []string // Workspaces are the workspace paths in the history, for the filter
	Statuses       []Status // Statuses are the statuses of finished builds, for the filter
	Days           int      // Days is the history length; 0 if the history is off
	Version, Title string
	User           string // User is the token name of a remote session; empty on the local web listener
}

func (s *Server) overview(r *http.Request) overviewView {
	finished := []Status{StatusSucceeded, StatusFailed, StatusCancelled, StatusSuperseded}
	all := s.matching(listQuery{statuses: finished})
	workspaces := make([]string, 0, len(all))
	for _, b := range all {
		workspaces = append(workspaces, b.Workspace.Path)
	}
	slices.Sort(workspaces)
	query := r.URL.Query()
	status := Status(query.Get("status"))
	if !slices.Contains(finished, status) {
		status = ""
	}
	workspace := query.Get("workspace")
	history := slices.DeleteFunc(all, func(b Build) bool {
		return (workspace != "" && b.Workspace.Path != workspace) || (status != "" && b.Status != status)
	})
	pages := max(1, (len(history)+historyPageSize-1)/historyPageSize)
	page, err := strconv.Atoi(query.Get("page"))
	if err != nil || page < 1 {
		page = 1
	}
	page = min(page, pages) // a page that the history removed shows the last page
	start := (page - 1) * historyPageSize
	view := overviewView{
		Running:    s.page(listQuery{statuses: []Status{StatusQueued, StatusRunning}, limit: maxPageSize}).Items,
		History:    history[start:min(start+historyPageSize, len(history))],
		Page:       page,
		Pages:      pages,
		Workspace:  workspace,
		Status:     status,
		Workspaces: slices.Compact(workspaces),
		Statuses:   finished,
		Version:    s.version,
		Title:      "Builds",
	}
	view.User, _ = clientName(r.Context())
	if s.store != nil {
		view.Days = s.cfg.History.Days
	}
	return view
}

// Filtered is set if a filter is active
func (v overviewView) Filtered() bool {
	return v.Workspace != "" || v.Status != ""
}

// Link is the address of a history page with the filter of v
func (v overviewView) Link(path string, page int) string {
	query := url.Values{}
	if v.Workspace != "" {
		query.Set("workspace", v.Workspace)
	}
	if v.Status != "" {
		query.Set("status", string(v.Status))
	}
	query.Set("page", strconv.Itoa(page))
	return path + "?" + query.Encode()
}

// pageLinkView is the data of a pager link
type pageLinkView struct {
	Page, Fragment, Label string
}

func (s *Server) overviewPage(w http.ResponseWriter, r *http.Request) {
	s.render(w, "overview", s.overview(r))
}

func (s *Server) runningFragment(w http.ResponseWriter, r *http.Request) {
	s.render(w, "running", s.overview(r))
}

func (s *Server) historyFragment(w http.ResponseWriter, r *http.Request) {
	s.render(w, "history", s.overview(r))
}

// buildView is the data of the build page and its fragments
type buildView struct {
	Build          Build
	Graph          graphView
	Live           bool   // Live is set while the build is queued or running
	Selected       string // Selected is the configuration whose output is shown
	Output         *outputView
	Version, Title string
	User           string // User is the token name of a remote session; empty on the local web listener
}

// outputView is the output of one configuration from the event index Start on
type outputView struct {
	BuildID       string
	Configuration string
	Status        ConfigurationStatus
	Lines         []Event // Lines are output and outputTruncated events
	After         int     // After is the event index for the next poll
	Live          bool    // Live is set while more output can come
	Empty         bool    // Empty is set when the configuration ended without output
}

// buildFor writes a 404 page if there is no build with the path id
func (s *Server) buildFor(w http.ResponseWriter, r *http.Request) *build {
	b := s.find(r.PathValue("id"))
	if b == nil {
		http.Error(w, "no build with id "+r.PathValue("id"), http.StatusNotFound)
	}
	return b
}

func (s *Server) newBuildView(b *build, selected string) buildView {
	info := b.snapshot()
	if configurationOf(&info, selected) == nil {
		selected = ""
	}
	view := buildView{Build: info, Graph: layoutGraph(info, selected), Live: !b.done(), Selected: selected, Version: s.version, Title: "Build " + info.ID}
	if selected != "" {
		view.Output = newOutputView(b, selected, 0)
	}
	return view
}

func (s *Server) buildPage(w http.ResponseWriter, r *http.Request) {
	if b := s.buildFor(w, r); b != nil {
		view := s.newBuildView(b, r.URL.Query().Get("configuration"))
		view.User, _ = clientName(r.Context())
		s.render(w, "build", view)
	}
}

func (s *Server) summaryFragment(w http.ResponseWriter, r *http.Request) {
	if b := s.buildFor(w, r); b != nil {
		s.render(w, "summary", s.newBuildView(b, r.URL.Query().Get("configuration")))
	}
}

// outputFragment returns the output panel, or with after only the new lines and the next poller
func (s *Server) outputFragment(w http.ResponseWriter, r *http.Request) {
	b := s.buildFor(w, r)
	if b == nil {
		return
	}
	configuration := r.URL.Query().Get("configuration")
	if info := b.snapshot(); configurationOf(&info, configuration) == nil {
		http.Error(w, "no configuration "+configuration, http.StatusNotFound)
		return
	}
	after, err := strconv.Atoi(r.URL.Query().Get("after"))
	if err != nil {
		s.render(w, "output", newOutputView(b, configuration, 0))
		return
	}
	s.render(w, "output-more", newOutputView(b, configuration, max(after, 0)))
}

func newOutputView(b *build, configuration string, start int) *outputView {
	b.mu.Lock()
	defer b.mu.Unlock()
	view := &outputView{BuildID: b.info.ID, Configuration: configuration, After: len(b.events)}
	if c := configurationOf(&b.info, configuration); c != nil {
		view.Status = c.Status
		view.Live = c.Status == ConfigurationPending || c.Status == ConfigurationRunning
	}
	if start > len(b.events) {
		start = len(b.events)
	}
	for _, e := range b.events[start:] {
		if e.Configuration != configuration || (e.Type != EventOutput && e.Type != EventOutputTruncated) {
			continue
		}
		// the shell writes each echo argument separately; one span per run of the same stream is enough
		if n := len(view.Lines); n > 0 && e.Type == EventOutput && view.Lines[n-1].Type == EventOutput && view.Lines[n-1].Stream == e.Stream {
			view.Lines[n-1].Data += e.Data
			continue
		}
		view.Lines = append(view.Lines, e)
	}
	view.Empty = !view.Live && !slices.ContainsFunc(b.events, func(e Event) bool { return e.Configuration == configuration && e.Type == EventOutput })
	return view
}

// render executes a template into a buffer first, so that an error becomes a 500 response
func (s *Server) render(w http.ResponseWriter, name string, data any) {
	s.renderStatus(w, http.StatusOK, name, data)
}

func (s *Server) renderStatus(w http.ResponseWriter, status int, name string, data any) {
	var buf bytes.Buffer
	if err := pages.ExecuteTemplate(&buf, name, data); err != nil {
		s.log.Error("web page", "template", name, "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_, _ = buf.WriteTo(w)
}

// formatTime formats a time in the local time zone; templates pass *time.Time values after a nil check
func formatTime(t time.Time) string {
	return t.Local().Format("2 Jan 2006 15:04:05")
}

// formatDuration returns the time from start to end, or to now if end is nil
func formatDuration(start, end *time.Time) string {
	if start == nil {
		return ""
	}
	stop := time.Now()
	if end != nil {
		stop = *end
	}
	d := stop.Sub(*start).Round(time.Second)
	if d < time.Minute {
		return fmt.Sprintf("%ds", int(d.Seconds()))
	}
	return fmt.Sprintf("%dm %02ds", int(d.Minutes()), int(d.Seconds())%60)
}
