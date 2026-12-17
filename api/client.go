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

package api

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"

	"github.com/monobuild/monobuild/internal/files"
	"github.com/monobuild/monobuild/internal/version"
)

// ErrCancelled is the result of a build that was cancelled
var ErrCancelled = errors.New("build cancelled")

// Client talks to a daemon over its Unix socket or, with a token, over TLS
type Client struct {
	http  *http.Client
	base  string // base is the URL prefix of the API paths
	token string // token is the bearer token; empty for the socket
}

// NewClient returns a client for the daemon socket
func NewClient(socket string) *Client {
	transport := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", socket)
	}}
	return &Client{http: &http.Client{Transport: transport}, base: "http://monobuild"}
}

// NewRemoteClient returns a client for a daemon at an https URL; roots nil means the system certificate roots
func NewRemoteClient(baseURL, token string, roots *x509.CertPool) (*Client, error) {
	u, err := url.Parse(baseURL)
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return nil, fmt.Errorf("remote daemon address %q: must be an https URL", baseURL)
	}
	if token == "" {
		return nil, errors.New("a remote daemon needs a token: set MONOBUILD_CLI_DAEMON_TOKEN")
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.TLSClientConfig = &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS13}
	return &Client{http: &http.Client{Transport: transport}, base: strings.TrimSuffix(u.String(), "/"), token: token}, nil
}

// Endpoint is a daemon that a client connects to, for example an entry of the client configuration of mb-cli
type Endpoint struct {
	Address   string `json:"address"`   // Address is a socket path or the https URL of a remote daemon; empty: DefaultSocket
	CA        string `json:"ca"`        // CA is the PEM file of the certificate authority of a remote daemon; empty: the system roots
	TokenFile string `json:"tokenFile"` // TokenFile has the token of a remote daemon and must have mode 0600
}

// Remote reports whether the endpoint is on another machine, so the daemon cannot read local directories
func (e Endpoint) Remote() bool { return strings.Contains(e.Address, "://") }

// Connect returns a client for the endpoint and its address; a remote daemon gets the token from TokenFile, else token
func (e Endpoint) Connect(token string) (*Client, string, error) {
	address := e.Address
	if address == "" {
		socket, err := DefaultSocket()
		return NewClient(socket), socket, err
	}
	if !e.Remote() {
		return NewClient(address), address, nil
	}
	var roots *x509.CertPool
	if e.CA != "" {
		pem, err := os.ReadFile(e.CA)
		if err != nil {
			return nil, address, err
		}
		roots = x509.NewCertPool()
		if !roots.AppendCertsFromPEM(pem) {
			return nil, address, fmt.Errorf("%s: no PEM certificate", e.CA)
		}
	}
	if e.TokenFile != "" {
		content, err := files.ReadPrivate(e.TokenFile)
		if err != nil {
			return nil, address, err
		}
		token = strings.TrimSpace(string(content))
	}
	client, err := NewRemoteClient(address, token, roots)
	return client, address, err
}

// Info returns the daemon resource
func (c *Client) Info(ctx context.Context) (Info, error) {
	var info Info
	err := c.do(ctx, http.MethodGet, "/v1/daemon", nil, http.StatusOK, &info)
	return info, err // c.do fills info; Go does not order a plain operand against a call
}

// Create starts a build
func (c *Client) Create(ctx context.Context, request BuildRequest) (Build, error) {
	var build Build
	err := c.do(ctx, http.MethodPost, "/v1/builds", request, http.StatusCreated, &build)
	return build, err // c.do fills build; Go does not order a plain operand against a call
}

// Artifacts returns the artifacts of a build
func (c *Client) Artifacts(ctx context.Context, id string) ([]Artifact, error) {
	var list ArtifactList
	err := c.do(ctx, http.MethodGet, "/v1/builds/"+url.PathEscape(id)+"/artifacts", nil, http.StatusOK, &list)
	return list.Items, err
}

// DownloadArtifact writes one artifact of a build to w
func (c *Client) DownloadArtifact(ctx context.Context, id, artifactPath string, w io.Writer) error {
	segments := strings.Split(artifactPath, "/")
	for i, segment := range segments {
		segments[i] = url.PathEscape(segment)
	}
	resp, err := c.send(ctx, http.MethodGet, "/v1/builds/"+url.PathEscape(id)+"/artifacts/"+strings.Join(segments, "/"), nil, http.StatusOK)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, err = io.Copy(w, resp.Body)
	return err
}

// Cancel cancels a queued or running build
func (c *Client) Cancel(ctx context.Context, id string) error {
	return c.do(ctx, http.MethodDelete, "/v1/builds/"+id, nil, http.StatusAccepted, nil)
}

// CreateWatch starts a watch for the localPath workspace of request; it replaces a watch of the same directory
func (c *Client) CreateWatch(ctx context.Context, request BuildRequest) (Watch, error) {
	var watch Watch
	resp, err := c.send(ctx, http.MethodPost, "/v1/watches", request, http.StatusCreated, http.StatusOK)
	if err != nil {
		return watch, err
	}
	defer resp.Body.Close()
	err = json.NewDecoder(resp.Body).Decode(&watch)
	return watch, err
}

// Watches returns the watches of the daemon
func (c *Client) Watches(ctx context.Context) ([]Watch, error) {
	var list WatchList
	err := c.do(ctx, http.MethodGet, "/v1/watches", nil, http.StatusOK, &list)
	return list.Items, err
}

// DeleteWatch ends a watch
func (c *Client) DeleteWatch(ctx context.Context, id string) error {
	return c.do(ctx, http.MethodDelete, "/v1/watches/"+id, nil, http.StatusNoContent, nil)
}

// Events calls handle for each event of the build until the stream ends or handle returns an error
func (c *Client) Events(ctx context.Context, id string, handle func(Event) error) error {
	resp, err := c.send(ctx, http.MethodGet, "/v1/builds/"+id+"/events", nil, http.StatusOK)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	decoder := json.NewDecoder(resp.Body)
	for {
		var event Event
		if err := decoder.Decode(&event); errors.Is(err, io.EOF) {
			return nil
		} else if err != nil {
			return err
		}
		if err := handle(event); err != nil {
			return err
		}
	}
}

// Run creates a build, writes its output to stdout and stderr and returns its result.
// Cancelling ctx cancels the build; Run still waits for the build to finish.
// If a newer build of the same workspace replaces the queued build, Run follows the newer build.
// For an upload workspace, Run uploads the files that the daemon does not have, from Workspace.Path.
func (c *Client) Run(ctx context.Context, request BuildRequest, stdout, stderr io.Writer) error {
	return c.RunFrom(ctx, request, request.Workspace.Path, stdout, stderr)
}

// RunFrom is Run with the files of an upload workspace in dir, for example a checkout of Workspace.Path
func (c *Client) RunFrom(ctx context.Context, request BuildRequest, dir string, stdout, stderr io.Writer) error {
	build, err := c.Create(ctx, request)
	var problem *Problem
	if errors.As(err, &problem) && problem.Code == "BLOBS_MISSING" {
		if err := c.Upload(request.Workspace, dir, problem.Missing, stderr); err != nil {
			return err
		}
		build, err = c.Create(ctx, request)
	}
	if err != nil {
		return err
	}
	var current atomic.Value // current is the id of the followed build, which ctx cancels
	current.Store(build.ID)
	stop := context.AfterFunc(ctx, func() { _ = c.Cancel(context.Background(), current.Load().(string)) })
	defer stop()

	for id := build.ID; ; {
		next, err := c.follow(id, stdout, stderr)
		if next == "" {
			return err
		}
		fmt.Fprintf(stderr, "monobuild: build %s was replaced by the newer build %s of the same directory, following it\n", id, next)
		id = next
		current.Store(id)
		if ctx.Err() != nil { // ctx ended before current changed; the new build is not cancelled yet
			_ = c.Cancel(context.Background(), id)
		}
	}
}

// follow writes the output of a build; it returns the id of the newer build if the build was superseded
func (c *Client) follow(id string, stdout, stderr io.Writer) (string, error) {
	result := errors.New("the event stream ended before the build finished")
	next := ""
	err := c.Events(context.Background(), id, func(e Event) error {
		switch e.Type {
		case EventOutput:
			w := stdout
			if e.Stream == "stderr" {
				w = stderr
			}
			_, err := io.WriteString(w, e.Data)
			return err
		case EventConfigurationUnmet:
			fmt.Fprintf(stderr, "monobuild: %s skipped: %s\n", e.Configuration, e.Error)
		case EventQueued:
			if e.WaitingFor != "" {
				fmt.Fprintf(stderr, "monobuild: waiting for build %s in the same directory\n", e.WaitingFor)
			} else {
				fmt.Fprintln(stderr, "monobuild: waiting for a free build slot")
			}
		case EventFinished:
			switch e.Status {
			case StatusSucceeded:
				result = nil
			case StatusCancelled:
				result = ErrCancelled
			case StatusSuperseded:
				next = e.SupersededBy
			default:
				result = errors.New(e.Error)
			}
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	return next, result
}

// do sends a request and decodes the response body into out if out is not nil
func (c *Client) do(ctx context.Context, method, path string, body any, want int, out any) error {
	resp, err := c.send(ctx, method, path, body, want)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if out == nil {
		return nil
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

// send sends a request; a status other than want becomes an error, a *Problem if the daemon sent one
// send sends a request; a body that is an io.Reader is sent as it is, other bodies as JSON
func (c *Client) send(ctx context.Context, method, path string, body any, want ...int) (*http.Response, error) {
	reader, raw := body.(io.Reader)
	if body != nil && !raw {
		content, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		reader = bytes.NewReader(content)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, reader)
	if err != nil {
		return nil, err
	}
	if f, ok := reader.(interface{ Stat() (fs.FileInfo, error) }); ok { // a file: let the daemon refuse a large one before it gets sent
		if info, err := f.Stat(); err == nil {
			req.ContentLength = info.Size()
		}
	}
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	req.Header.Set(ClientVersionHeader, version.Number)
	switch {
	case raw:
		req.Header.Set("Content-Type", "application/octet-stream")
	case body != nil:
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	if slices.Contains(want, resp.StatusCode) {
		return resp, nil
	}
	defer resp.Body.Close()
	var problem Problem
	if err := json.NewDecoder(resp.Body).Decode(&problem); err == nil && problem.Code != "" {
		return nil, &problem
	}
	return nil, fmt.Errorf("%s %s: %s", method, path, resp.Status)
}

// DefaultSocket returns the default socket path: in XDG_RUNTIME_DIR, else in the user cache directory
func DefaultSocket() (string, error) {
	if dir := os.Getenv("XDG_RUNTIME_DIR"); dir != "" {
		return filepath.Join(dir, "monobuild.sock"), nil
	}
	dir, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "monobuild", "monobuild.sock"), nil
}
