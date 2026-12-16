package methods

import (
	"context"
	"crypto/x509"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"

	"github.com/monobuild/monobuild"
	"github.com/monobuild/monobuild/daemon"
)

// runInDaemon sends the build for dir to the daemon and shows its output; the first SIGINT or SIGTERM cancels the build
func runInDaemon(dir string, o Options) error {
	client, address, err := daemonClient(o)
	if err != nil {
		return err
	}
	info, err := client.Info(context.Background())
	var problem *daemon.Problem
	if errors.As(err, &problem) { // the daemon answered, for example with a refused token
		return fmt.Errorf("daemon at %s: %w", address, err)
	}
	if err != nil {
		return fmt.Errorf("daemon not reachable at %s: %w (start it with `monobuild daemon install` or `monobuild daemon`, or run without --daemon)", address, err)
	}
	if !compatible(versionNumber, info.Version) {
		return fmt.Errorf("daemon version %s does not match client version %s", info.Version, versionNumber)
	}

	workspace := daemon.Workspace{Type: daemon.WorkspaceLocalPath, Path: dir}
	if strings.Contains(address, "://") { // a remote daemon cannot read this directory
		if err := checkLabels(dir, o, info.Labels); err != nil {
			return fmt.Errorf("daemon at %s: %w", address, err)
		}
		cacheFile, err := daemon.DefaultHashCache(dir)
		if err != nil {
			cacheFile = "" // without a cache directory every file is hashed
		}
		files, skipped, err := daemon.Manifest(dir, cacheFile)
		if err != nil {
			return err
		}
		for _, path := range skipped {
			fmt.Fprintf(os.Stderr, "monobuild: not uploaded: %s\n", path)
		}
		workspace = daemon.Workspace{Type: daemon.WorkspaceUpload, Path: dir, Files: files}
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	context.AfterFunc(ctx, stop) // a second signal stops the client at once

	return client.Run(ctx, daemon.BuildRequest{
		Workspace:          workspace,
		Limit:              o.Limit,
		DisableParallelism: o.NoParallelism,
		MarkerName:         o.Marker,
		SkipUnmet:          o.SkipUnmet,
	}, os.Stdout, os.Stderr)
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

// compatible reports whether two versions have the same major number; a version without a number, such as develop, matches all
func compatible(a, b string) bool {
	major := func(v string) string {
		m, _, _ := strings.Cut(strings.TrimPrefix(v, "v"), ".")
		return m
	}
	ma, mb := major(a), major(b)
	_, errA := strconv.Atoi(ma)
	_, errB := strconv.Atoi(mb)
	return errA != nil || errB != nil || ma == mb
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
