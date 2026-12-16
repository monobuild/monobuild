package methods

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"strconv"
	"syscall"

	"github.com/monobuild/monobuild/daemon"
)

// RunDaemon runs the build daemon until SIGINT or SIGTERM
func RunDaemon(configPath string) error {
	cfg, err := daemon.LoadConfig(configPath)
	if err != nil {
		return err
	}
	if cfg.LogLevel != "" {
		SetLogLevel(cfg.LogLevel)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return daemon.New(cfg, versionNumber).Serve(ctx)
}

// PrintToken prints a new client token and the entry for the daemon configuration
func PrintToken(name string) {
	token, hash := daemon.NewToken()
	fmt.Printf("token (give it to the client as MONOBUILD_DAEMON_TOKEN; it is not shown again):\n  %s\n\n", token)
	fmt.Printf("entry for remote.tokens in the daemon configuration (role: read, build or admin):\n  - name: %s\n    role: build\n    sha256: %s\n", strconv.Quote(name), hash)
}
