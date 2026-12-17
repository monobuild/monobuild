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
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/monobuild/monobuild/internal/files"
	"tailscale.com/client/tailscale/apitype"
	"tailscale.com/ipn/ipnstate"
	"tailscale.com/tailcfg"
	"tailscale.com/tsnet"
)

// tailscaleOwner lets only the Tailscale user who owns the node through
type tailscaleOwner struct {
	whoIs func(ctx context.Context, remoteAddr string) (*apitype.WhoIsResponse, error)
	owner tailcfg.UserID
}

func (t *tailscaleOwner) protect(s *Server, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		who, err := t.whoIs(r.Context(), r.RemoteAddr)
		if err != nil {
			s.log.Warn("tailscale whois", "remote", r.RemoteAddr, "err", err)
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		// tagged nodes have the tagged-devices user, so they never match
		if who.UserProfile == nil || who.UserProfile.ID != t.owner {
			login := ""
			if who.UserProfile != nil {
				login = who.UserProfile.LoginName
			}
			s.log.Warn("tailscale user is not the owner of the node", "user", login)
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// tailscaleLog returns the UserLogf of the node: the login URL is a warning, so that the default log level shows
// it; tsnet repeats it every few seconds until the node is logged in. The other messages are information.
func tailscaleLog(log *slog.Logger) func(format string, args ...any) {
	return func(format string, args ...any) {
		msg := "tailscale: " + strings.TrimSpace(fmt.Sprintf(format, args...))
		if strings.Contains(format, "go to: %s") { // tsnet: "To start this tsnet server, restart with TS_AUTHKEY set, or go to: %s"
			log.Warn(msg + " (or set web.tailscale.authKeyFile)")
			return
		}
		log.Info(msg)
	}
}

// owner returns the user who owns the node and the login name of that user
func owner(status *ipnstate.Status) (tailcfg.UserID, string, error) {
	if status.Self == nil {
		return 0, "", errors.New("tailscale sent no status of the node")
	}
	// a tagged node belongs to no user, so there is no owner to allow
	if status.Self.IsTagged() {
		return 0, "", errors.New("the node is tagged; log it in with a user account or an auth key without tags, or use auth oidc")
	}
	profile, ok := status.User[status.Self.UserID]
	if status.Self.UserID == 0 || !ok || profile.LoginName == "" {
		return 0, "", errors.New("cannot find the owner of the node")
	}
	return status.Self.UserID, profile.LoginName, nil
}

// listenTailscale joins the tailnet and serves the web UI over HTTPS on port 443 with a Tailscale certificate.
// Without state in the directory it uses the auth key, or it logs a login URL and waits.
func (s *Server) listenTailscale(ctx context.Context) (*http.Server, net.Listener, error) {
	cfg := s.cfg.Web.Tailscale
	if !cfg.Enabled {
		return nil, nil, nil
	}
	authKey := ""
	if cfg.AuthKeyFile != "" {
		content, err := files.ReadPrivate(cfg.AuthKeyFile)
		if err != nil {
			return nil, nil, fmt.Errorf("web.tailscale.authKeyFile: %w", err)
		}
		authKey = strings.TrimSpace(string(content))
	}
	ts := &tsnet.Server{
		Hostname: cfg.Hostname,
		Dir:      cfg.Dir,
		AuthKey:  authKey,
		UserLogf: tailscaleLog(s.log),
	}
	fail := func(err error) (*http.Server, net.Listener, error) {
		_ = ts.Close()
		return nil, nil, fmt.Errorf("tailscale: %w", err)
	}
	status, err := ts.Up(ctx)
	if err != nil {
		return fail(err)
	}
	base := "https://" + strings.TrimSuffix(status.Self.DNSName, ".")
	var handler http.Handler
	switch cfg.Auth {
	case TailscaleAuthOIDC:
		handler, err = s.oidcRoutes(base + "/auth/callback")
		if err != nil {
			return fail(err)
		}
	default:
		id, login, err := owner(status)
		if err != nil {
			return fail(err)
		}
		lc, err := ts.LocalClient()
		if err != nil {
			return fail(err)
		}
		auth := &tailscaleOwner{whoIs: lc.WhoIs, owner: id}
		handler = securityHeaders(auth.protect(s, s.webMux()))
		s.log.Info("tailscale web UI only for the owner of the node", "owner", login)
	}
	ln, err := ts.ListenTLS("tcp", ":443")
	if err != nil {
		return fail(err)
	}
	s.mu.Lock()
	s.tailscaleURL, s.tailscale = base, ts
	s.mu.Unlock()
	s.log.Info("web UI on the tailnet", "url", base)
	return &http.Server{Handler: handler, ReadHeaderTimeout: 10 * time.Second}, ln, nil
}
