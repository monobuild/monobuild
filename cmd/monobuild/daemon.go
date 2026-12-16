package main

import (
	"context"
	"encoding/json/v2"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/monobuild/monobuild/cmd/internal/methods"
	"github.com/monobuild/monobuild/daemon"
	"github.com/monobuild/monobuild/internal/version"
)

// RunDaemon runs the build daemon until SIGINT or SIGTERM
func RunDaemon(configPath string) error {
	cfg, err := daemon.LoadConfig(configPath)
	if err != nil {
		return err
	}
	methods.SetLogger(cfg.LogLevel)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return daemon.New(cfg, version.Number).Serve(ctx)
}

// PrintToken prints a new client token and the entry for the daemon configuration
func PrintToken(name string) {
	token, hash := daemon.NewToken()
	fmt.Printf("token (give it to the client as MONOBUILD_CLI_DAEMON_TOKEN; it is not shown again):\n  %s\n\n", token)
	entry, err := json.Marshal(struct {
		Name   string `json:"name"`
		Role   string `json:"role"`
		SHA256 string `json:"sha256"`
	}{name, "build", hash})
	if err != nil {
		panic(err) // three strings always marshal
	}
	fmt.Printf("entry for remote.tokens in the daemon configuration (role: read, build or admin):\n  %s\n", entry)
}
