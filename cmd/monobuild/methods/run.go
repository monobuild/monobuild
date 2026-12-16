package methods

import (
	"errors"
	"io"
	"os"
	"os/exec"

	"github.com/monobuild/monobuild"
	"github.com/monobuild/monobuild/mise"
	"github.com/sirupsen/logrus"
	"github.com/spf13/viper"
)

// Run is the wrapper to call the monobuild library
func Run() error {
	PrintHeader()

	dir, err := os.Getwd()
	if err != nil {
		return err
	}

	if viper.GetBool("daemon") {
		return runInDaemon(dir)
	}

	cfg := monobuild.NewMonoBuild(dir)
	cfg.DisableParallelism = viper.GetBool("no-parallelism")
	cfg.MarkerName = viper.GetString("marker")
	if !viper.GetBool("no-mise") {
		misePath := viper.GetString("mise-path")
		tools, err := mise.New(misePath)
		switch {
		case err == nil:
			tools.Output = func(*monobuild.BuildConfiguration) io.Writer { return os.Stderr }
			cfg.Prepare = tools.Prepare
		case misePath == "" && errors.Is(err, exec.ErrNotFound):
			logrus.Debug("mise is not installed, tools are not installed")
		default:
			return err
		}
	}

	if err := cfg.LoadConfigurations(); err != nil {
		return err
	}
	if err := cfg.Setup(viper.GetString("limit")); err != nil {
		return err
	}
	return cfg.Run()
}
