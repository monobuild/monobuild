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
	"embed"
	"io/fs"
	"net"
	"net/http"
	"time"
)

//go:embed web/static
var webFiles embed.FS

// webRoutes returns the handler of the web UI: HTML pages and static files, no JSON API
func (s *Server) webRoutes() http.Handler {
	static, _ := fs.Sub(webFiles, "web/static") // the path is fixed by the embed directive
	mux := http.NewServeMux()
	mux.Handle("GET /static/", http.StripPrefix("/static/", http.FileServerFS(static)))
	mux.HandleFunc("GET /{$}", s.overviewPage)
	mux.HandleFunc("GET /fragments/running", s.runningFragment)
	mux.HandleFunc("GET /fragments/history", s.historyFragment)
	mux.HandleFunc("GET /builds/{id}", s.buildPage)
	mux.HandleFunc("GET /builds/{id}/summary", s.summaryFragment)
	mux.HandleFunc("GET /builds/{id}/output", s.outputFragment)
	return securityHeaders(mux)
}

// securityHeaders allows only resources from the daemon itself and no framing
func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data:; frame-ancestors 'none'")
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
	handler := s.webRoutes()
	host, _, _ := net.SplitHostPort(s.cfg.Web.Listen)
	if isLoopback(host) {
		handler = loopbackHosts(handler)
	} else {
		s.log.Warnf("the web UI on %s has no authentication: everyone who can connect can read the build output", s.cfg.Web.Listen)
	}
	s.webURL = "http://" + ln.Addr().String()
	s.log.Infof("web UI on %s", s.webURL)
	return &http.Server{Handler: handler, ReadHeaderTimeout: 10 * time.Second}, ln, nil
}
