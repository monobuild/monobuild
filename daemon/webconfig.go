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
	"errors"
	"fmt"
	"net"
	"net/url"
	"path/filepath"
	"regexp"

	"github.com/monobuild/monobuild/internal/files"
)

// OIDCConfig logs users in to the web UI with OpenID Connect, on the remote and on the Tailscale listener.
// It replaces the token login of the web UI; the API keeps its bearer tokens.
type OIDCConfig struct {
	Issuer   string `json:"issuer"`   // Issuer is the URL of the provider; https, or http on localhost
	ClientID string `json:"clientID"` // ClientID is the client at the provider
	// ClientSecretFile holds the client secret (mode 0600); empty for a public client
	ClientSecretFile string `json:"clientSecretFile"`
	// RedirectURL is the URL of /auth/callback on the remote listener as the browser sees it; needed with
	// remote.listen. The Tailscale listener uses https://<its DNS name>/auth/callback.
	RedirectURL string `json:"redirectURL"`
	// Group must be in the groups claim; default monobuild; an empty string lets each user of the issuer in
	Group  *string  `json:"group"`
	Scopes []string `json:"scopes"` // default openid, email, profile, groups
}

// TailscaleConfig serves the web UI on the tailnet, over HTTPS with a Tailscale certificate
type TailscaleConfig struct {
	Enabled  bool   `json:"enabled"`
	Hostname string `json:"hostname"` // Hostname is the name of the node in the tailnet; needed, no default
	// Dir keeps the state of the node; default DefaultTailscaleDirectory
	Dir string `json:"dir"`
	// AuthKeyFile holds an auth key for the first start (mode 0600); empty logs a login URL
	AuthKeyFile string `json:"authKeyFile"`
	// Auth is owner (only the Tailscale user who owns the node) or oidc (web.oidc); default owner
	Auth string `json:"auth"`
}

// The values of TailscaleConfig.Auth
const (
	TailscaleAuthOwner = "owner"
	TailscaleAuthOIDC  = "oidc"
)

// DefaultTailscaleDirectory is next to the history: $XDG_STATE_HOME/monobuild/tailscale or the same on macOS
func DefaultTailscaleDirectory() (string, error) {
	history, err := DefaultHistoryDirectory()
	return filepath.Join(filepath.Dir(history), "tailscale"), err
}

// hostLabel is a DNS label as Tailscale accepts it for a node name
var hostLabel = regexp.MustCompile(`^[a-zA-Z0-9]([a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?$`)

// checkWeb checks and completes web.oidc and web.tailscale; remoteListen is remote.listen
func (w *WebConfig) checkWeb(remoteListen, home string) error {
	ts := &w.Tailscale
	if ts.Enabled {
		if ts.Hostname == "" {
			return errors.New("web.tailscale.hostname must be set when web.tailscale.enabled is true; there is no default")
		}
		if !hostLabel.MatchString(ts.Hostname) {
			return fmt.Errorf("web.tailscale.hostname %q: only letters, digits and -, at most 63", ts.Hostname)
		}
		switch ts.Auth {
		case "":
			ts.Auth = TailscaleAuthOwner
		case TailscaleAuthOwner, TailscaleAuthOIDC:
		default:
			return fmt.Errorf("web.tailscale.auth must be %s or %s", TailscaleAuthOwner, TailscaleAuthOIDC)
		}
		if ts.Auth == TailscaleAuthOIDC && w.OIDC == nil {
			return errors.New("web.tailscale.auth oidc needs web.oidc")
		}
		if ts.Dir == "" {
			var err error
			if ts.Dir, err = DefaultTailscaleDirectory(); err != nil {
				return err
			}
		}
		ts.Dir, ts.AuthKeyFile = files.ExpandHome(ts.Dir, home), files.ExpandHome(ts.AuthKeyFile, home)
	}
	o := w.OIDC
	if o == nil {
		return nil
	}
	if remoteListen == "" && (!ts.Enabled || ts.Auth != TailscaleAuthOIDC) {
		return errors.New("web.oidc is not used: it needs remote.listen or web.tailscale with auth oidc")
	}
	if o.ClientID == "" {
		return errors.New("web.oidc.clientID must be set")
	}
	if err := secureURL(o.Issuer); err != nil {
		return fmt.Errorf("web.oidc.issuer: %w", err)
	}
	if remoteListen != "" {
		u, err := url.Parse(o.RedirectURL)
		if err != nil || u.Scheme != "https" || u.Host == "" || u.Path != "/auth/callback" {
			return errors.New("web.oidc.redirectURL must be https://<host of the remote listener>/auth/callback")
		}
	}
	if o.Group == nil {
		group := "monobuild"
		o.Group = &group
	}
	if len(o.Scopes) == 0 {
		o.Scopes = []string{"openid", "email", "profile", "groups"}
	}
	o.ClientSecretFile = files.ExpandHome(o.ClientSecretFile, home)
	return nil
}

// secureURL accepts an https URL, and http only for a localhost host (tests and local providers)
func secureURL(raw string) error {
	u, err := url.Parse(raw)
	switch {
	case err != nil || u.Host == "":
		return fmt.Errorf("%q is not a URL", raw)
	case u.Scheme == "https":
		return nil
	case u.Scheme == "http" && isLoopback(hostOnly(u.Host)):
		return nil
	}
	return fmt.Errorf("%q must use https", raw)
}

func hostOnly(hostport string) string {
	if host, _, err := net.SplitHostPort(hostport); err == nil {
		return host
	}
	return hostport
}
