package methods

import (
	"context"
	"os"
	"os/signal"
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
