package methods

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"

	"github.com/monobuild/monobuild"
	"github.com/monobuild/monobuild/mise"
)

// Run is the wrapper to call the monobuild library
func Run(o Options) error {
	PrintHeader(o.Quiet)

	dir, err := os.Getwd()
	if err != nil {
		return err
	}

	if o.Daemon {
		return runInDaemon(dir, o)
	}
	return buildLocal(context.Background(), dir, o)
}

// buildLocal runs the build of dir in this process
func buildLocal(ctx context.Context, dir string, o Options) error {
	cfg := monobuild.NewMonoBuild(dir)
	cfg.DisableParallelism = o.NoParallelism
	cfg.MarkerName = o.Marker
	if !o.NoMise {
		misePath := o.MisePath
		tools, err := mise.New(misePath)
		switch {
		case err == nil:
			tools.Output = func(*monobuild.BuildConfiguration) io.Writer { return os.Stderr }
			cfg.Prepare = tools.Prepare
		case misePath == "" && errors.Is(err, exec.ErrNotFound):
			slog.Debug("mise is not installed, tools are not installed")
		default:
			return err
		}
	}

	if err := cfg.LoadConfigurations(); err != nil {
		return err
	}
	cfg.Labels = monobuild.HostLabels(o.Labels...)
	cfg.SkipUnmet = o.SkipUnmet
	if err := cfg.Setup(o.Limit); err != nil {
		return unmetHint(err)
	}
	printUnmet(cfg)
	return cfg.RunContext(ctx)
}

// unmetHint adds the flag that skips unmet configurations to their error
func unmetHint(err error) error {
	var unmet *monobuild.UnmetError
	if errors.As(err, &unmet) {
		return fmt.Errorf("%w; -skip-unmet skips them", err)
	}
	return err
}

// printUnmet names the configurations that Setup skipped because the host lacks a required label
func printUnmet(mb *monobuild.MonoBuild) {
	for _, stage := range mb.Stages() {
		for _, c := range stage.Configurations {
			if reason := c.Unmet(); reason != "" {
				fmt.Fprintf(os.Stderr, "monobuild: %s skipped: %s\n", c.Label, reason)
			}
		}
	}
}
