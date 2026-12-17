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

// Package daemon runs builds for clients that connect over a Unix socket.
package daemon

import (
	"bytes"
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/monobuild/monobuild/api"
	"github.com/monobuild/monobuild/internal/files"
	"github.com/monobuild/monobuild/scm"
)

// Config is the configuration of the daemon
type Config struct {
	Socket         string            `json:"socket"`         // Socket is the path of the Unix socket; default DefaultSocket
	MaxBuilds      int               `json:"maxBuilds"`      // MaxBuilds is the number of builds that run at the same time; default 1
	AllowedRoots   []string          `json:"allowedRoots"`   // AllowedRoots are the directories that can contain workspaces; default the home directory
	Labels         []string          `json:"labels"`         // Labels are added to os:<GOOS> and arch:<GOARCH>; a marker requires labels with its requires field
	Environment    map[string]string `json:"environment"`    // Environment is added to the environment of each build
	Timeout        time.Duration     `json:"timeout"`        // Timeout stops a build after this time; 0 means no limit
	LogLevel       slog.Level        `json:"logLevel"`       // LogLevel is the log level of the daemon: debug, info (default), warn or error
	MaxOutputBytes int64             `json:"maxOutputBytes"` // MaxOutputBytes limits the kept output per build configuration; default 2 MiB
	Mise           MiseConfig        `json:"mise"`
	History        HistoryConfig     `json:"history"`
	Web            WebConfig         `json:"web"`
	Queue          QueueConfig       `json:"queue"`
	Watch          WatchConfig       `json:"watch"`
	Remote         RemoteConfig      `json:"remote"`
	Uploads        UploadsConfig     `json:"uploads"`
	Secrets        []SecretsConfig   `json:"secrets"`
	Artifacts      ArtifactsConfig   `json:"artifacts"`
	// Workers are the daemons that run the configurations of the builds; with workers this daemon runs no commands
	Workers []api.Endpoint `json:"workers"`
}

// ArtifactsConfig configures where the daemon keeps artifacts; they need the history, which lists and removes them
type ArtifactsConfig struct {
	// Bucket is a gocloud.dev/blob URL: s3://bucket?region=eu-central-1, gs://bucket, mem:// or file:///dir;
	// default a directory in the history directory
	Bucket   string `json:"bucket"`
	MaxBytes int64  `json:"maxBytes"` // MaxBytes limits the artifacts of one build; default 100 MiB
	// KeepBuilds is the number of builds per project (client and workspace path) whose artifacts stay; default 1,
	// so a new build with artifacts removes those of older builds. history.days still applies.
	KeepBuilds int `json:"keepBuilds"`
}

// SecretsConfig adds the variables of an env file to the builds of one workspace and masks their values in the output
type SecretsConfig struct {
	Client string `json:"client"` // Client is the token name; empty for builds over the socket
	Path   string `json:"path"`   // Path is the workspace path: on this machine for the socket, on the client for uploads
	File   string `json:"file"`   // File has KEY=VALUE lines and must have mode 0600; read at each build start
}

// UploadsConfig configures the storage of uploaded workspaces
type UploadsConfig struct {
	Directory string `json:"directory"` // Directory keeps the blobs and workspaces; default DefaultUploadsDirectory
	Days      int    `json:"days"`      // Days removes a workspace that no build used for this many days; default 30
	// MaxFileBytes limits one uploaded file; default 100 MiB
	MaxFileBytes int64 `json:"maxFileBytes"`
	// MaxBytes limits the stored content of all uploads together; default 10 GiB. Files that builds make in the
	// workspaces do not count.
	MaxBytes int64 `json:"maxBytes"`
}

// RemoteConfig configures the TLS listener for clients on other machines
type RemoteConfig struct {
	Listen  string        `json:"listen"`  // Listen is the TCP address, for example :7780; empty means off
	TLSCert string        `json:"tlsCert"` // TLSCert is the PEM file of the certificate chain
	TLSKey  string        `json:"tlsKey"`  // TLSKey is the PEM file of the private key
	Tokens  []TokenConfig `json:"tokens"`  // Tokens are the clients that can connect
}

// TokenConfig is one client token; the daemon keeps only its hash
type TokenConfig struct {
	Name   string `json:"name"`   // Name identifies the client in logs and builds
	Role   string `json:"role"`   // Role is read, build or admin; default build
	SHA256 string `json:"sha256"` // SHA256 is the hex SHA-256 of the token, as monobuild token prints it
}

// WatchConfig configures the watches of git repositories
type WatchConfig struct {
	Interval time.Duration `json:"interval"` // Interval is the time between two looks at HEAD; default 5s
}

// QueueConfig configures the queue of builds that wait for their workspace or a slot
type QueueConfig struct {
	// RunAll runs every queued build; by default a new build replaces a queued build of the same workspace with the same options
	RunAll bool `json:"runAll"`
}

// WebConfig configures the web UI
type WebConfig struct {
	Listen    string          `json:"listen"` // Listen is the localhost address of the web UI, for example 127.0.0.1:7781; empty means off
	OIDC      *OIDCConfig     `json:"oidc"`   // OIDC is the login of the web UI on the remote and the Tailscale listener; nil: token login
	Tailscale TailscaleConfig `json:"tailscale"`
}

// HistoryConfig configures the build history on disk
type HistoryConfig struct {
	Disabled  bool   `json:"disabled"`  // Disabled keeps finished builds only 10 minutes in memory
	Days      int    `json:"days"`      // Days is how long builds are kept; default 7
	Directory string `json:"directory"` // Directory is where builds are stored; default DefaultHistoryDirectory
}

// DefaultHistoryDirectory returns $XDG_STATE_HOME/monobuild/history, else a per-user state directory
func DefaultHistoryDirectory() (string, error) {
	if dir := os.Getenv("XDG_STATE_HOME"); dir != "" {
		return filepath.Join(dir, "monobuild", "history"), nil
	}
	if runtime.GOOS == "darwin" {
		dir, err := os.UserConfigDir()
		return filepath.Join(dir, "monobuild", "history"), err
	}
	home, err := os.UserHomeDir()
	return filepath.Join(home, ".local", "state", "monobuild", "history"), err
}

// DefaultUploadsDirectory returns <user cache dir>/monobuild/uploads; the content can be uploaded again
func DefaultUploadsDirectory() (string, error) {
	dir, err := os.UserCacheDir()
	return filepath.Join(dir, "monobuild", "uploads"), err
}

// MiseConfig configures the mise integration
type MiseConfig struct {
	Disabled bool   `json:"disabled"` // Disabled turns the mise integration off
	Path     string `json:"path"`     // Path is the mise binary; empty means mise from PATH if installed
}

// DefaultConfigPath returns the well-known path of the daemon configuration
func DefaultConfigPath() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "monobuild", "daemon.json"), nil
}

// ConfigOptions decode the configuration: an unknown member is an error, and a duration is a string such as "30m"
var ConfigOptions = json.JoinOptions(
	json.RejectUnknownMembers(true),
	json.WithUnmarshalers(json.UnmarshalFunc(func(data []byte, d *time.Duration) error {
		var text string
		if err := json.Unmarshal(data, &text); err != nil {
			return err
		}
		v, err := time.ParseDuration(text)
		*d = v
		return err
	})),
)

// fileExists reports whether path exists; an error other than not-exist counts as exists, so the caller looks closer
func fileExists(path string) bool {
	_, err := os.Stat(path)
	return !errors.Is(err, fs.ErrNotExist)
}

// LoadConfig reads the configuration from path and sets defaults.
// An empty path means DefaultConfigPath; that file is optional, a given path is not.
func LoadConfig(path string) (Config, error) {
	var cfg Config
	explicit := path != ""
	if !explicit {
		p, err := DefaultConfigPath()
		if err != nil {
			return cfg, err
		}
		path = p
	}

	content, err := os.ReadFile(path)
	switch {
	case err == nil && len(bytes.TrimSpace(content)) > 0:
		if err := json.Unmarshal(content, &cfg, ConfigOptions); err != nil {
			if ext := filepath.Ext(path); ext == ".yaml" || ext == ".yml" {
				return cfg, fmt.Errorf("%s: the configuration is JSON now; convert it with `monobuild migrate`: %w", path, err)
			}
			return cfg, fmt.Errorf("%s: %w", path, err)
		}
	case err == nil:
	case explicit || !errors.Is(err, fs.ErrNotExist):
		return cfg, err
	default: // an old daemon.yaml must not be ignored without a word
		if old := strings.TrimSuffix(path, ".json") + ".yaml"; fileExists(old) {
			return cfg, fmt.Errorf("%s is YAML; the configuration is JSON now: convert it with `monobuild migrate`", old)
		}
	}

	if err := cfg.setDefaults(); err != nil {
		return cfg, fmt.Errorf("%s: %w", path, err)
	}
	return cfg, nil
}

// setDefaults fills empty values and checks the configuration
func (cfg *Config) setDefaults() error {
	if cfg.MaxBuilds < 0 || cfg.Timeout < 0 || cfg.MaxOutputBytes < 0 || cfg.History.Days < 0 || cfg.Uploads.Days < 0 ||
		cfg.Uploads.MaxFileBytes < 0 || cfg.Uploads.MaxBytes < 0 || cfg.Artifacts.MaxBytes < 0 || cfg.Artifacts.KeepBuilds < 0 || cfg.Watch.Interval < 0 {
		return errors.New("maxBuilds, timeout, maxOutputBytes, history.days, the uploads limits, artifacts.maxBytes, artifacts.keepBuilds and watch.interval must not be negative")
	}
	cfg.Artifacts.KeepBuilds = cmp.Or(cfg.Artifacts.KeepBuilds, 1)
	cfg.Watch.Interval = cmp.Or(cfg.Watch.Interval, scm.DefaultInterval)
	cfg.Artifacts.MaxBytes = cmp.Or(cfg.Artifacts.MaxBytes, 100<<20)
	cfg.History.Days = cmp.Or(cfg.History.Days, 7)
	cfg.Uploads.Days = cmp.Or(cfg.Uploads.Days, 30)
	cfg.Uploads.MaxFileBytes = cmp.Or(cfg.Uploads.MaxFileBytes, 100<<20)
	cfg.Uploads.MaxBytes = cmp.Or(cfg.Uploads.MaxBytes, 10<<30)
	if cfg.Web.Listen != "" {
		host, _, err := net.SplitHostPort(cfg.Web.Listen)
		if err != nil {
			return fmt.Errorf("web.listen: %w", err)
		}
		if !isLoopback(host) {
			return fmt.Errorf("web.listen %q: only localhost addresses; for other machines use remote.listen, which serves the web UI with a login", cfg.Web.Listen)
		}
	}
	if slices.ContainsFunc(cfg.Labels, func(label string) bool { return label == "" || strings.TrimSpace(label) != label }) {
		return errors.New("labels: a label is empty or has spaces around it")
	}
	if err := cfg.Remote.check(); err != nil {
		return fmt.Errorf("remote: %w", err)
	}
	if cfg.History.Directory == "" {
		var err error
		if cfg.History.Directory, err = DefaultHistoryDirectory(); err != nil {
			return err
		}
	}
	if cfg.Uploads.Directory == "" {
		var err error
		if cfg.Uploads.Directory, err = DefaultUploadsDirectory(); err != nil {
			return err
		}
	}
	cfg.MaxBuilds = cmp.Or(cfg.MaxBuilds, 1)
	cfg.MaxOutputBytes = cmp.Or(cfg.MaxOutputBytes, 2<<20)

	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	if cfg.Socket == "" {
		if cfg.Socket, err = api.DefaultSocket(); err != nil {
			return err
		}
	}
	cfg.Socket = files.ExpandHome(cfg.Socket, home)
	cfg.History.Directory = files.ExpandHome(cfg.History.Directory, home)
	cfg.Uploads.Directory = files.ExpandHome(cfg.Uploads.Directory, home)
	cfg.Remote.TLSCert = files.ExpandHome(cfg.Remote.TLSCert, home)
	cfg.Remote.TLSKey = files.ExpandHome(cfg.Remote.TLSKey, home)
	if err := cfg.Web.checkWeb(cfg.Remote.Listen, home); err != nil {
		return err
	}
	for i, secrets := range cfg.Secrets {
		if secrets.Path == "" || secrets.File == "" {
			return fmt.Errorf("secrets[%d]: path and file must be set", i)
		}
		cfg.Secrets[i].File = files.ExpandHome(secrets.File, home)
	}
	for i, w := range cfg.Workers {
		switch {
		case w.Address == "":
			return fmt.Errorf("workers[%d]: address must be set", i)
		case w.Remote() && w.TokenFile == "":
			return fmt.Errorf("workers[%d]: a remote worker needs tokenFile", i)
		case cfg.History.Disabled:
			return errors.New("workers need the history: the artifacts of a configuration go to the workers of its dependents")
		}
		cfg.Workers[i] = api.Endpoint{Address: files.ExpandHome(w.Address, home), CA: files.ExpandHome(w.CA, home), TokenFile: files.ExpandHome(w.TokenFile, home)}
	}
	if len(cfg.AllowedRoots) == 0 {
		cfg.AllowedRoots = []string{home}
	}
	for i, root := range cfg.AllowedRoots {
		cfg.AllowedRoots[i] = files.ExpandHome(root, home)
		if !filepath.IsAbs(cfg.AllowedRoots[i]) {
			return fmt.Errorf("allowed root %q is not absolute", root)
		}
	}
	return nil
}

// check needs TLS and at least one token if the remote listener is on
func (r *RemoteConfig) check() error {
	if r.Listen == "" {
		return nil
	}
	if _, _, err := net.SplitHostPort(r.Listen); err != nil {
		return fmt.Errorf("listen: %w", err)
	}
	if r.TLSCert == "" || r.TLSKey == "" || len(r.Tokens) == 0 {
		return errors.New("listen needs tlsCert, tlsKey and at least one token")
	}
	names := make(map[string]bool)
	for i, token := range r.Tokens {
		if token.Name == "" || names[token.Name] {
			return fmt.Errorf("tokens[%d]: the name must be set and unique", i)
		}
		names[token.Name] = true
		if b, err := hex.DecodeString(token.SHA256); err != nil || len(b) != sha256.Size {
			return fmt.Errorf("tokens[%d]: sha256 must be 64 hex digits", i)
		}
		if roleRank(cmp.Or(token.Role, RoleBuild)) == 0 {
			return fmt.Errorf("tokens[%d]: role must be %s, %s or %s", i, RoleRead, RoleBuild, RoleAdmin)
		}
	}
	return nil
}
