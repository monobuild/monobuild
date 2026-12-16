// Copyright © 2026 Sascha Andres <monobuild@sascha.livingit.de>
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package cmd

import (
	"fmt"
	"log/slog"
	"os"
	"strings"

	"github.com/monobuild/monobuild"
	"github.com/monobuild/monobuild/cmd/monobuild/methods"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

var cfgFile string

// rootCmd represents the base command when called without any subcommands
var rootCmd = &cobra.Command{
	Use:   "monobuild",
	Short: "run a build",
	Long: `Called without an argument monobuild will run a mono repository build with the 
default flags or the ones provided in the configuration file.`,
	SilenceUsage: true,
	PersistentPreRunE: func(cmd *cobra.Command, args []string) error {
		if err := methods.ConfigureLogging(viper.GetString("log-level")); err != nil {
			return err
		}
		// here and not in initConfig: the logger is ready only now
		if file := viper.ConfigFileUsed(); file != "" {
			slog.Info("using config file", "path", file)
		}
		return nil
	},
	RunE: func(cmd *cobra.Command, args []string) error {
		return methods.Run()
	},
}

// Execute adds all child commands to the root command and sets flags appropriately.
// This is called by main.main(). It only needs to happen once to the rootCmd.
func Execute() {
	// cobra prints the error
	if err := rootCmd.Execute(); err != nil {
		os.Exit(1)
	}
}

func init() {
	cobra.OnInitialize(initConfig)
	flags := rootCmd.PersistentFlags()
	flags.StringVar(&cfgFile, "config", "", "config file (default is $HOME/.monobuild.yaml)")
	flags.BoolP("no-parallelism", "s", false, "disable parallel execution of steps")
	flags.BoolP("quiet", "q", false, "Do not show header (version info and name)")
	flags.StringP("log-level", "l", "warn", "log level: debug, info, warn or error; the log goes to stderr as JSON")
	flags.StringP("marker", "m", monobuild.DefaultMarkerName, "name of marker file")
	flags.StringP("limit", "o", "", "build only this build configuration and its dependencies")
	flags.Bool("no-mise", false, "do not install mise tools or add the mise environment")
	flags.String("mise-path", "", "path of the mise binary (default: mise from PATH if installed)")
	flags.Bool("daemon", false, "send the build to the daemon instead of running it here")
	flags.String("daemon-address", "", "socket of the daemon or https URL of a remote daemon (default: $XDG_RUNTIME_DIR/monobuild.sock, else <user cache dir>/monobuild/monobuild.sock); the token of a remote daemon comes from MONOBUILD_DAEMON_TOKEN or daemon-token in the config file")
	flags.String("daemon-ca", "", "PEM file of the certificate authority of a remote daemon (default: the system roots)")

	for _, name := range []string{"no-parallelism", "quiet", "log-level", "marker", "limit", "no-mise", "mise-path", "daemon", "daemon-address", "daemon-ca"} {
		if err := viper.BindPFlag(name, flags.Lookup(name)); err != nil {
			panic(err)
		}
	}
}

// initConfig reads in config file and ENV variables if set.
func initConfig() {
	if cfgFile != "" {
		// Use config file from the flag.
		viper.SetConfigFile(cfgFile)
	} else {
		// Find home directory.
		home, err := os.UserHomeDir()
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}

		// Search config in home directory with name ".monobuild" (without extension).
		viper.AddConfigPath(home)
		viper.SetConfigName(".monobuild")
	}

	// read MONOBUILD_LIMIT etc., not unrelated variables such as LIMIT
	viper.SetEnvPrefix("monobuild")
	viper.SetEnvKeyReplacer(strings.NewReplacer("-", "_"))
	viper.AutomaticEnv()

	// If a config file is found, read it in.
	_ = viper.ReadInConfig()
}
