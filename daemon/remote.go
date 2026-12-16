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
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"net"
	"net/http"
	"strings"
	"time"
)

// tokenPrefix marks monobuild tokens, so that secret scanners and people can recognize them
const tokenPrefix = "mbt_"

// NewToken returns a random client token and its hash for the daemon configuration
func NewToken() (token, hash string) {
	token = tokenPrefix + rand.Text()
	return token, HashToken(token)
}

// HashToken returns the hex SHA-256 of a token; a fast hash is enough because tokens are random, not passwords
func HashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// The roles of a token; each role can do what the roles before it can
const (
	RoleRead  = "read"  // read builds, events and the web UI
	RoleBuild = "build" // also create builds, upload content and cancel its own builds
	RoleAdmin = "admin" // also cancel the builds of other clients
)

// roleRank orders the roles; 0 means an unknown role
func roleRank(role string) int {
	switch role {
	case RoleRead:
		return 1
	case RoleBuild:
		return 2
	case RoleAdmin:
		return 3
	}
	return 0
}

// can reports whether the request may do what role allows; requests over the socket may do everything
func (s *Server) can(r *http.Request, role string) bool {
	name, remote := clientName(r.Context())
	return !remote || roleRank(s.roles[name]) >= roleRank(role)
}

// allow writes 403 and returns false if the request may not do what role allows
func (s *Server) allow(w http.ResponseWriter, r *http.Request, role, action string) bool {
	if s.can(r, role) {
		return true
	}
	writeProblem(w, r, http.StatusForbidden, "FORBIDDEN", "only a token with the role "+role+" or higher can "+action, nil)
	return false
}

type clientKey struct{}

// clientName returns the token name of a remote request; ok is false for a request over the socket
func clientName(ctx context.Context) (name string, ok bool) {
	name, ok = ctx.Value(clientKey{}).(string)
	return name, ok
}

// authenticate lets only requests with a configured bearer token through and stores the token name in the context
func (s *Server) authenticate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		token, found := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		name, known := s.tokens[HashToken(token)]
		if !found || !known {
			w.Header().Set("WWW-Authenticate", `Bearer realm="monobuild"`)
			writeProblem(w, r, http.StatusUnauthorized, "UNAUTHENTICATED", "a valid bearer token is required", nil)
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), clientKey{}, name)))
	})
}

// listenRemote opens the TLS listener for remote clients; it returns nil if it is off
func (s *Server) listenRemote() (*http.Server, net.Listener, error) {
	if s.cfg.Remote.Listen == "" {
		return nil, nil, nil
	}
	cert, err := tls.LoadX509KeyPair(s.cfg.Remote.TLSCert, s.cfg.Remote.TLSKey)
	if err != nil {
		return nil, nil, err
	}
	ln, err := tls.Listen("tcp", s.cfg.Remote.Listen, &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS13})
	if err != nil {
		return nil, nil, err
	}
	s.remoteURL = "https://" + ln.Addr().String()
	s.log.Infof("remote clients and web UI on %s", s.remoteURL)
	return &http.Server{Handler: s.remoteRoutes(), ReadHeaderTimeout: 10 * time.Second}, ln, nil
}

// remoteRoutes serves the API with bearer tokens and the web UI with a login
func (s *Server) remoteRoutes() http.Handler {
	s.tokens = make(map[string]string, len(s.cfg.Remote.Tokens))
	s.roles = make(map[string]string, len(s.cfg.Remote.Tokens))
	for _, token := range s.cfg.Remote.Tokens {
		s.tokens[strings.ToLower(token.SHA256)] = token.Name
		s.roles[token.Name] = cmp.Or(token.Role, RoleBuild)
	}
	mux := http.NewServeMux()
	mux.Handle("/v1/", s.authenticate(s.routes()))
	if s.oidc != nil { // the OpenID Connect login replaces the token login of the web UI
		ui, _ := s.oidcRoutes(s.cfg.Web.OIDC.RedirectURL) // fails only without s.oidc
		mux.Handle("/", ui)
		return mux
	}
	web := s.webMux()
	web.HandleFunc("GET /login", s.loginPage)
	web.HandleFunc("POST /login", s.login)
	web.HandleFunc("POST /logout", s.logout)
	mux.Handle("/", securityHeaders(http.NewCrossOriginProtection().Handler(s.sessions.require(web))))
	return mux
}
