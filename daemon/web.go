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
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"io/fs"
	"net"
	"net/http"
	"time"
)

//go:embed web/static
var webFiles embed.FS

// webRoutes returns the handler of the local web UI: HTML pages and static files, no JSON API
func (s *Server) webRoutes() http.Handler {
	return securityHeaders(s.webMux())
}

// webMux returns the pages and static files of the web UI
func (s *Server) webMux() *http.ServeMux {
	mux := http.NewServeMux()
	mux.Handle("GET /static/", http.StripPrefix("/static/", staticFiles()))
	mux.HandleFunc("GET /{$}", s.overviewPage)
	mux.HandleFunc("GET /fragments/running", s.runningFragment)
	mux.HandleFunc("GET /fragments/history", s.historyFragment)
	mux.HandleFunc("GET /builds/{id}", s.buildPage)
	mux.HandleFunc("GET /builds/{id}/summary", s.summaryFragment)
	mux.HandleFunc("GET /builds/{id}/output", s.outputFragment)
	mux.HandleFunc("GET /builds/{id}/artifacts/{path...}", s.getArtifact)
	return mux
}

// staticFiles serves the embedded files with an ETag: embedded files have no modification time,
// so without it the browser cannot revalidate and loads them again on each page
func staticFiles() http.Handler {
	static, _ := fs.Sub(webFiles, "web/static") // the path is fixed by the embed directive
	etags := make(map[string]string)
	_ = fs.WalkDir(static, ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := fs.ReadFile(static, path)
		if err != nil {
			return err
		}
		sum := sha256.Sum256(data)
		etags[path] = `"` + hex.EncodeToString(sum[:12]) + `"`
		return nil
	})
	files := http.FileServerFS(static)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if etag, ok := etags[r.URL.Path]; ok {
			w.Header().Set("ETag", etag) // http.ServeContent answers If-None-Match with 304
			w.Header().Set("Cache-Control", "no-cache")
		}
		files.ServeHTTP(w, r)
	})
}

// securityHeaders allows only resources from the daemon itself and no framing
func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data:; form-action 'self'; frame-ancestors 'none'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		next.ServeHTTP(w, r)
	})
}

// loopbackHosts allows only local host names; a page from another site that resolves its name to 127.0.0.1 is refused
func loopbackHosts(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host, _, err := net.SplitHostPort(r.Host)
		if err != nil {
			host = r.Host
		}
		if !isLoopback(host) {
			http.Error(w, "unknown host", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// isLoopback reports whether host is localhost or a loopback IP address
func isLoopback(host string) bool {
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// listenWeb opens the web listener; it returns nil if the web UI is off
func (s *Server) listenWeb() (*http.Server, net.Listener, error) {
	if s.cfg.Web.Listen == "" {
		return nil, nil, nil
	}
	ln, err := net.Listen("tcp", s.cfg.Web.Listen)
	if err != nil {
		return nil, nil, err
	}
	handler := loopbackHosts(s.webRoutes()) // the config allows only loopback addresses
	s.webURL = "http://" + ln.Addr().String()
	s.log.Infof("web UI on %s", s.webURL)
	return &http.Server{Handler: handler, ReadHeaderTimeout: 10 * time.Second}, ln, nil
}
