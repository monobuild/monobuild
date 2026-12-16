package methods

import (
	"context"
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
	socket := viper.GetString("daemon-address")
	if socket == "" {
		var err error
		if socket, err = daemon.DefaultSocket(); err != nil {
			return err
		}
	}
	client := daemon.NewClient(socket)
	info, err := client.Info(context.Background())
	if err != nil {
		return fmt.Errorf("daemon not reachable at %s: %w (start it with `monobuild daemon install` or `monobuild daemon`, or run without --daemon)", socket, err)
	}
	if !compatible(versionNumber, info.Version) {
		return fmt.Errorf("daemon version %s does not match client version %s", info.Version, versionNumber)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	context.AfterFunc(ctx, stop) // a second signal stops the client at once

	return client.Run(ctx, daemon.BuildRequest{
		Workspace:          daemon.Workspace{Type: daemon.WorkspaceLocalPath, Path: dir},
		Limit:              viper.GetString("limit"),
		DisableParallelism: viper.GetBool("no-parallelism"),
		MarkerName:         viper.GetString("marker"),
	}, os.Stdout, os.Stderr)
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
