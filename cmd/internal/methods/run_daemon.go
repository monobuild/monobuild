package methods

import (
	"context"
	"crypto/x509"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/monobuild/monobuild"
	"github.com/monobuild/monobuild/daemon"
	"github.com/monobuild/monobuild/internal/version"
)

// runInDaemon sends the build for dir to the daemon and shows its output; the first SIGINT or SIGTERM cancels the build
func runInDaemon(dir string, o Options) error {
	d, err := connect(o)
	if err != nil {
		return err
	}
	cacheFile, err := daemon.DefaultHashCache(dir)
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
	client  *daemon.Client
	address string
	info    daemon.Info
}

// remote reports whether the daemon is on another machine, so it cannot read local directories
func (d connection) remote() bool { return strings.Contains(d.address, "://") }

// connect returns the daemon of o after it checked that the daemon answers with a compatible version
func connect(o Options) (connection, error) {
	client, address, err := daemonClient(o)
	if err != nil {
		return connection{}, err
	}
	info, err := client.Info(context.Background())
	var problem *daemon.Problem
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
	workspace := daemon.Workspace{Type: daemon.WorkspaceLocalPath, Path: path}
	if d.remote() {
		if err := checkLabels(src, o, d.info.Labels); err != nil {
			return fmt.Errorf("daemon at %s: %w", d.address, err)
		}
		files, skipped, err := daemon.Manifest(src, cacheFile)
		if err != nil {
			return err
		}
		for _, p := range skipped {
			fmt.Fprintf(os.Stderr, "monobuild: not uploaded: %s\n", p)
		}
		workspace = daemon.Workspace{Type: daemon.WorkspaceUpload, Path: path, Files: files}
	}
	return d.client.Run(ctx, buildRequest(workspace, o), os.Stdout, os.Stderr)
}

// buildRequest returns the request for the workspace with the build options of o
func buildRequest(workspace daemon.Workspace, o Options) daemon.BuildRequest {
	return daemon.BuildRequest{
		Workspace:          workspace,
		Limit:              o.Limit,
		DisableParallelism: o.NoParallelism,
		MarkerName:         o.Marker,
		SkipUnmet:          o.SkipUnmet,
	}
}

// daemonClient returns a client for o.DaemonAddress: a socket path or the https URL of a remote daemon
func daemonClient(o Options) (*daemon.Client, string, error) {
	address := o.DaemonAddress
	if address == "" {
		socket, err := daemon.DefaultSocket()
		return daemon.NewClient(socket), socket, err
	}
	if !strings.Contains(address, "://") {
		return daemon.NewClient(address), address, nil
	}
	var roots *x509.CertPool
	if ca := o.DaemonCA; ca != "" {
		pem, err := os.ReadFile(ca)
		if err != nil {
			return nil, address, err
		}
		roots = x509.NewCertPool()
		if !roots.AppendCertsFromPEM(pem) {
			return nil, address, fmt.Errorf("%s: no PEM certificate", ca)
		}
	}
	client, err := daemon.NewRemoteClient(address, o.DaemonToken, roots)
	return client, address, err
}

// checkLabels refuses a build that the daemon would refuse for unmet requirements, before the upload.
// shortcut: it reads the local markers, also those that .monobuildignore leaves out of the upload; leave such a marker out with --limit.
func checkLabels(dir string, o Options, labels []string) error {
	if labels == nil { // an older daemon reports no labels and checks no requirements
		return nil
	}
	mb := monobuild.NewMonoBuild(dir)
	mb.MarkerName, mb.Labels, mb.SkipUnmet = o.Marker, labels, o.SkipUnmet
	if err := mb.LoadConfigurations(); err != nil {
		return nil // the daemon reports invalid markers
	}
	var unmet *monobuild.UnmetError
	if err := mb.Setup(o.Limit); errors.As(err, &unmet) {
		return unmetHint(err)
	}
	return nil
}
