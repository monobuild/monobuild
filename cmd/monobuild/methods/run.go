package methods

import (
	"os"

	"github.com/monobuild/monobuild"
	"github.com/spf13/viper"
)

// Run is the wrapper to call the monobuild library
func Run() error {
	PrintHeader()

	dir, err := os.Getwd()
	if err != nil {
		return err
	}

	cfg := monobuild.NewMonoBuild(dir)
	cfg.DisableParallelism = viper.GetBool("no-parallelism")
	cfg.MarkerName = viper.GetString("marker")

	if err := cfg.LoadConfigurations(); err != nil {
		return err
	}
	if err := cfg.Setup(viper.GetString("limit")); err != nil {
		return err
	}
	return cfg.Run()
}
