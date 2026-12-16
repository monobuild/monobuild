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

	"github.com/monobuild/monobuild/daemon"
	"github.com/spf13/viper"
)

// runInDaemon sends the build for dir to the daemon and shows its output; the first SIGINT or SIGTERM cancels the build
func runInDaemon(dir string) error {
	client, address, err := daemonClient()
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
		cacheFile, err := daemon.DefaultHashCache(dir)
		if err != nil {
			cacheFile = "" // without a cache directory every file is hashed
		}
		files, skipped, err := daemon.Manifest(dir, cacheFile)
		if err != nil {
			return err
		}
		for _, path := range skipped {
			fmt.Fprintf(os.Stderr, "monobuild: not uploaded, not a regular file: %s\n", path)
		}
		workspace = daemon.Workspace{Type: daemon.WorkspaceUpload, Path: dir, Files: files}
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	context.AfterFunc(ctx, stop) // a second signal stops the client at once

	return client.Run(ctx, daemon.BuildRequest{
		Workspace:          workspace,
		Limit:              viper.GetString("limit"),
		DisableParallelism: viper.GetBool("no-parallelism"),
		MarkerName:         viper.GetString("marker"),
	}, os.Stdout, os.Stderr)
}

// daemonClient returns a client for daemon-address: a socket path or the https URL of a remote daemon
func daemonClient() (*daemon.Client, string, error) {
	address := viper.GetString("daemon-address")
	if address == "" {
		socket, err := daemon.DefaultSocket()
		return daemon.NewClient(socket), socket, err
	}
	if !strings.Contains(address, "://") {
		return daemon.NewClient(address), address, nil
	}
	if viper.InConfig("daemon-token") && os.Getenv("MONOBUILD_DAEMON_TOKEN") == "" {
		if err := checkTokenFile(viper.ConfigFileUsed()); err != nil {
			return nil, address, err
		}
	}
	var roots *x509.CertPool
	if ca := viper.GetString("daemon-ca"); ca != "" {
		pem, err := os.ReadFile(ca)
		if err != nil {
			return nil, address, err
		}
		roots = x509.NewCertPool()
		if !roots.AppendCertsFromPEM(pem) {
			return nil, address, fmt.Errorf("%s: no PEM certificate", ca)
		}
	}
	client, err := daemon.NewRemoteClient(address, viper.GetString("daemon-token"), roots)
	return client, address, err
}

// checkTokenFile refuses a config file with a token that other users can read
func checkTokenFile(path string) error {
	stat, err := os.Stat(path)
	if err != nil {
		return err
	}
	if stat.Mode().Perm()&0o077 != 0 {
		return fmt.Errorf("%s contains daemon-token but other users can read it: run chmod 600 %s", path, path)
	}
	return nil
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
