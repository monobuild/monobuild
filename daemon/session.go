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
	"net/http"
	"strings"
	"sync"
	"time"
)

const (
	sessionCookie = "__Host-monobuild_session" // __Host- makes the browser require Secure, Path=/ and no Domain
	sessionLength = 12 * time.Hour
)

// sessions are the web UI logins on the remote listener; they are kept in memory only
type sessions struct {
	mu    sync.Mutex
	items map[string]session
}

type session struct {
	name    string // name is the token name
	expires time.Time
}

func newSessions() *sessions {
	return &sessions{items: make(map[string]session)}
}

// create starts a session for a token name and removes expired sessions
func (ss *sessions) create(name string) (id string) {
	id = rand.Text()
	now := time.Now()
	ss.mu.Lock()
	defer ss.mu.Unlock()
	for key, s := range ss.items {
		if now.After(s.expires) {
			delete(ss.items, key)
		}
	}
	ss.items[id] = session{name: name, expires: now.Add(sessionLength)}
	return id
}

// lookup returns the token name of a session that has not expired
func (ss *sessions) lookup(id string) (string, bool) {
	ss.mu.Lock()
	defer ss.mu.Unlock()
	s, ok := ss.items[id]
	if !ok || time.Now().After(s.expires) {
		delete(ss.items, id)
		return "", false
	}
	return s.name, true
}

func (ss *sessions) remove(id string) {
	ss.mu.Lock()
	defer ss.mu.Unlock()
	delete(ss.items, id)
}

// require sends requests without a session to the login page; the login page and static files need no session
func (ss *sessions) require(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/login" || strings.HasPrefix(r.URL.Path, "/static/") {
			next.ServeHTTP(w, r)
			return
		}
		if cookie, err := r.Cookie(sessionCookie); err == nil {
			if name, ok := ss.lookup(cookie.Value); ok {
				next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), clientKey{}, name)))
				return
			}
		}
		if r.Header.Get("HX-Request") == "true" { // a poll after the session expired: load the login page instead of a fragment
			w.Header().Set("HX-Redirect", "/login")
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		http.Redirect(w, r, "/login", http.StatusSeeOther)
	})
}

// loginView is the data of the login page
type loginView struct {
	Version, Title, User, Error string
}

func (s *Server) loginPage(w http.ResponseWriter, _ *http.Request) {
	s.render(w, "login", loginView{Version: s.version, Title: "Log in"})
}

// login checks the token from the form and starts a session
func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	name, ok := s.tokens[HashToken(r.PostFormValue("token"))]
	if !ok {
		s.renderStatus(w, http.StatusUnauthorized, "login", loginView{Version: s.version, Title: "Log in", Error: "The token is not valid."})
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name: sessionCookie, Value: s.sessions.create(name), Path: "/",
		MaxAge: int(sessionLength.Seconds()), Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode,
	})
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	if cookie, err := r.Cookie(sessionCookie); err == nil {
		s.sessions.remove(cookie.Value)
	}
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Path: "/", MaxAge: -1, Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode})
	http.Redirect(w, r, "/login", http.StatusSeeOther)
}
