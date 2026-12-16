package methods

import (
	"errors"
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
	if err := cfg.Setup(o.Limit); err != nil {
		return err
	}
	return cfg.Run()
}
