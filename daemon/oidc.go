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
	"crypto/subtle"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/monobuild/monobuild/internal/files"
	"golang.org/x/oauth2"
)

// oidcCookie keeps state, nonce and PKCE verifier from the start of a login to the callback
const oidcCookie = "monobuild_oidc"

// oidcProvider is the OpenID Connect provider of the web UI. It reads the configuration of the issuer at the
// first login, and again after a failure, so that the daemon starts while the issuer cannot be reached.
type oidcProvider struct {
	cfg    OIDCConfig
	secret string
	ctx    context.Context // ctx lasts as long as the daemon: the provider uses it to read new signing keys

	mu       sync.Mutex
	provider *oidc.Provider
	verifier *oidc.IDTokenVerifier
}

func newOIDCProvider(ctx context.Context, cfg OIDCConfig) (*oidcProvider, error) {
	p := &oidcProvider{cfg: cfg, ctx: ctx}
	if cfg.ClientSecretFile != "" {
		content, err := files.ReadPrivate(cfg.ClientSecretFile)
		if err != nil {
			return nil, fmt.Errorf("web.oidc.clientSecretFile: %w", err)
		}
		p.secret = strings.TrimSpace(string(content))
	}
	return p, nil
}

func (p *oidcProvider) get() (*oidc.Provider, *oidc.IDTokenVerifier, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.provider == nil {
		provider, err := oidc.NewProvider(p.ctx, p.cfg.Issuer)
		if err != nil {
			return nil, nil, err
		}
		p.provider, p.verifier = provider, provider.Verifier(&oidc.Config{ClientID: p.cfg.ClientID})
	}
	return p.provider, p.verifier, nil
}

func (p *oidcProvider) oauth(provider *oidc.Provider, redirectURL string) *oauth2.Config {
	return &oauth2.Config{
		ClientID: p.cfg.ClientID, ClientSecret: p.secret, Endpoint: provider.Endpoint(),
		RedirectURL: redirectURL, Scopes: p.cfg.Scopes,
	}
}

// oidcRoutes serves the web UI with the OpenID Connect login; redirectURL is /auth/callback of the listener
func (s *Server) oidcRoutes(redirectURL string) (http.Handler, error) {
	if s.oidc == nil {
		return nil, errors.New("web.oidc is not configured")
	}
	web := s.webMux()
	web.HandleFunc("GET /login", s.oidcLoginPage)
	web.HandleFunc("GET /auth/login", func(w http.ResponseWriter, r *http.Request) { s.oidcStart(w, r, redirectURL) })
	web.HandleFunc("GET /auth/callback", func(w http.ResponseWriter, r *http.Request) { s.oidcCallback(w, r, redirectURL) })
	web.HandleFunc("POST /logout", s.logout)
	return securityHeaders(http.NewCrossOriginProtection().Handler(s.sessions.require(web))), nil
}

func (s *Server) oidcLoginPage(w http.ResponseWriter, _ *http.Request) {
	s.render(w, "login", loginView{Version: s.version, Title: "Log in", OIDC: true})
}

func (s *Server) oidcFail(w http.ResponseWriter, status int, message string, err error) {
	s.log.Warn("oidc login failed", "err", err)
	s.renderStatus(w, status, "login", loginView{Version: s.version, Title: "Log in", OIDC: true, Error: message})
}

// oidcStart sends the browser to the issuer
func (s *Server) oidcStart(w http.ResponseWriter, r *http.Request, redirectURL string) {
	provider, _, err := s.oidc.get()
	if err != nil {
		s.oidcFail(w, http.StatusBadGateway, "The identity provider cannot be reached.", err)
		return
	}
	state, nonce, verifier := rand.Text(), rand.Text(), oauth2.GenerateVerifier()
	http.SetCookie(w, &http.Cookie{
		Name: oidcCookie, Value: state + "." + nonce + "." + verifier, Path: "/auth/callback", MaxAge: 600,
		Secure: true, HttpOnly: true,
		SameSite: http.SameSiteLaxMode, // the callback is a navigation from the issuer, another site
	})
	url := s.oidc.oauth(provider, redirectURL).AuthCodeURL(state, oidc.Nonce(nonce), oauth2.S256ChallengeOption(verifier))
	http.Redirect(w, r, url, http.StatusFound)
}

// oidcCallback checks the answer of the issuer and starts a session
func (s *Server) oidcCallback(w http.ResponseWriter, r *http.Request, redirectURL string) {
	http.SetCookie(w, &http.Cookie{Name: oidcCookie, Path: "/auth/callback", MaxAge: -1, Secure: true, HttpOnly: true})
	c, err := r.Cookie(oidcCookie)
	if err != nil {
		s.oidcFail(w, http.StatusBadRequest, "The login expired. Log in again.", err)
		return
	}
	state, rest, _ := strings.Cut(c.Value, ".")
	nonce, verifier, _ := strings.Cut(rest, ".")
	q := r.URL.Query()
	if e := q.Get("error"); e != "" {
		s.oidcFail(w, http.StatusUnauthorized, "The identity provider did not log you in: "+e, errors.New(e+": "+q.Get("error_description")))
		return
	}
	if state == "" || subtle.ConstantTimeCompare([]byte(q.Get("state")), []byte(state)) != 1 {
		s.oidcFail(w, http.StatusBadRequest, "The login expired. Log in again.", errors.New("state does not match"))
		return
	}
	provider, verify, err := s.oidc.get()
	if err != nil {
		s.oidcFail(w, http.StatusBadGateway, "The identity provider cannot be reached.", err)
		return
	}
	token, err := s.oidc.oauth(provider, redirectURL).Exchange(r.Context(), q.Get("code"), oauth2.VerifierOption(verifier))
	if err != nil {
		s.oidcFail(w, http.StatusBadGateway, "The identity provider did not accept the login.", err)
		return
	}
	raw, _ := token.Extra("id_token").(string)
	id, err := verify.Verify(r.Context(), raw)
	if err != nil {
		s.oidcFail(w, http.StatusUnauthorized, "The identity provider sent no valid ID token.", err)
		return
	}
	if nonce == "" || subtle.ConstantTimeCompare([]byte(id.Nonce), []byte(nonce)) != 1 {
		s.oidcFail(w, http.StatusUnauthorized, "The login expired. Log in again.", errors.New("nonce does not match"))
		return
	}
	var claims struct {
		Username string   `json:"preferred_username"`
		Email    string   `json:"email"`
		Groups   []string `json:"groups"`
	}
	if err := id.Claims(&claims); err != nil {
		s.oidcFail(w, http.StatusUnauthorized, "The identity provider sent no valid ID token.", err)
		return
	}
	group := *s.oidc.cfg.Group
	if group != "" && !slices.Contains(claims.Groups, group) {
		groups, err := userInfoGroups(r.Context(), provider, token, id.Subject)
		if err != nil {
			s.oidcFail(w, http.StatusBadGateway, "The identity provider sent no groups.", err)
			return
		}
		if !slices.Contains(groups, group) {
			s.oidcFail(w, http.StatusForbidden, "You are not in the group "+group+".", fmt.Errorf("subject %s is not in group %s", id.Subject, group))
			return
		}
	}
	name := strings.TrimSpace(claims.Username)
	if name == "" {
		name = strings.TrimSpace(claims.Email)
	}
	if name == "" {
		name = id.Subject
	}
	s.startSession(w, name)
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

// userInfoGroups returns the groups from the userinfo endpoint: some issuers send them only there
func userInfoGroups(ctx context.Context, provider *oidc.Provider, token *oauth2.Token, subject string) ([]string, error) {
	if provider.UserInfoEndpoint() == "" {
		return nil, nil
	}
	info, err := provider.UserInfo(ctx, oauth2.StaticTokenSource(token))
	if err != nil {
		return nil, err
	}
	if info.Subject != subject {
		return nil, errors.New("userinfo is for another subject")
	}
	var claims struct {
		Groups []string `json:"groups"`
	}
	err = info.Claims(&claims)
	return claims.Groups, err
}
