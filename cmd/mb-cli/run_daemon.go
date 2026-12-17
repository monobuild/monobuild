package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/monobuild/monobuild"
	"github.com/monobuild/monobuild/api"
	"github.com/monobuild/monobuild/internal/version"
)

// runInDaemon sends the build for dir to the daemon and shows its output; the first SIGINT or SIGTERM cancels the build
func runInDaemon(dir string, o Options) error {
	d, err := choose(dir, o)
	if err != nil {
		return err
	}
	cacheFile, err := api.DefaultHashCache(dir)
	if err != nil {
		cacheFile = "" // without a cache directory every file is hashed
	}
	ctx, stop := interruptible()
	defer stop()
	return d.build(ctx, dir, dir, cacheFile, o)
}

// interruptible returns a context that the first SIGINT or SIGTERM cancels; a second signal stops the client at once
func interruptible() (context.Context, context.CancelFunc) {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	context.AfterFunc(ctx, stop)
	return ctx, stop
}

// connection is a daemon that answered and has a compatible version
type connection struct {
	client  *api.Client
	address string
	info    api.Info
}

// remote reports whether the daemon is on another machine, so it cannot read local directories
func (d connection) remote() bool { return api.Endpoint{Address: d.address}.Remote() }

// infoTimeout limits the wait for the first answer of a daemon, so that a host that is off does not stop the choice
const infoTimeout = 10 * time.Second

// connect returns the daemon at e after it checked that the daemon answers with a compatible version
func connect(e api.Endpoint, token string) (connection, error) {
	client, address, err := e.Connect(token)
	if err != nil {
		return connection{}, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), infoTimeout)
	defer cancel()
	info, err := client.Info(ctx)
	var problem *api.Problem
	if errors.As(err, &problem) { // the daemon answered, for example with a refused token
		return connection{}, fmt.Errorf("daemon at %s: %w", address, err)
	}
	if err != nil {
		return connection{}, fmt.Errorf("daemon not reachable at %s: %w (start it with `monobuild install` or `monobuild`, or run without --daemon)", address, err)
	}
	if !version.Compatible(version.Number, info.Version) {
		return connection{}, fmt.Errorf("daemon version %s does not match client version %s", info.Version, version.Number)
	}
	return connection{client, address, info}, nil
}

// build sends the build of the files in src to the daemon and shows its output; path is the directory that the
// daemon builds or, for a remote daemon, the client path of the upload (src can be a checkout of path); ctx cancels the build
func (d connection) build(ctx context.Context, src, path, cacheFile string, o Options) error {
	workspace := api.Workspace{Type: api.WorkspaceLocalPath, Path: path}
	if d.remote() {
		if err := checkLabels(src, o, d.info.Labels); err != nil {
			return fmt.Errorf("daemon at %s: %w", d.address, err)
		}
		files, skipped, err := api.Manifest(src, cacheFile)
		if err != nil {
			return err
		}
		for _, p := range skipped {
			fmt.Fprintf(os.Stderr, "monobuild: not uploaded: %s\n", p)
		}
		workspace = api.Workspace{Type: api.WorkspaceUpload, Path: path, Files: files}
	}
	return d.client.RunFrom(ctx, buildRequest(workspace, o), src, os.Stdout, os.Stderr)
}

// buildRequest returns the request for the workspace with the build options of o
func buildRequest(workspace api.Workspace, o Options) api.BuildRequest {
	return api.BuildRequest{
		Workspace:          workspace,
		Limit:              o.Limit,
		DisableParallelism: o.NoParallelism,
		MarkerName:         o.Marker,
		SkipUnmet:          o.SkipUnmet,
	}
}

// checkLabels refuses a build that the daemon would refuse for unmet requirements, before the upload
func checkLabels(dir string, o Options, labels []string) error {
	if reasons := unmet(dir, o, labels); len(reasons) > 0 && !o.SkipUnmet {
		return unmetHint(&monobuild.UnmetError{Labels: labels, Reasons: reasons})
	}
	return nil
}

// unmet returns the configurations of the build of dir that a host with the labels cannot run, as "label: reason"
func unmet(dir string, o Options, labels []string) []string {
	if labels == nil { // an older daemon reports no labels and checks no requirements
		return nil
	}
	mb := monobuild.NewMonoBuild(dir)
	mb.MarkerName, mb.Labels, mb.SkipUnmet = o.Marker, labels, true
	if mb.LoadConfigurations() != nil || mb.Setup(o.Limit) != nil {
		return nil // the daemon reports invalid markers and an unknown limit
	}
	var reasons []string
	for _, stage := range mb.Stages() {
		for _, c := range stage.Configurations {
			if reason := c.Unmet(); reason != "" {
				reasons = append(reasons, c.Label+": "+reason)
			}
		}
	}
	return reasons
}
