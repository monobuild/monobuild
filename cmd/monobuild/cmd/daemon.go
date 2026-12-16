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
	"github.com/monobuild/monobuild/cmd/monobuild/methods"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

// daemonCmd runs the build daemon in the foreground
var daemonCmd = &cobra.Command{
	Use:   "daemon",
	Short: "run the build daemon in the foreground",
	Long: `Run the build daemon in the foreground until it gets SIGINT or SIGTERM.

The daemon reads its configuration from --daemon-config, MONOBUILD_DAEMON_CONFIG
or <user config dir>/monobuild/daemon.yaml.`,
	RunE: func(cmd *cobra.Command, args []string) error {
		return methods.RunDaemon(viper.GetString("daemon-config"))
	},
}

var installCmd = &cobra.Command{
	Use:   "install",
	Short: "install the daemon as a launchd user agent (macOS) or systemd user service (Linux) and start it",
	Long: `Install the daemon as a user service and start it. An installed service is replaced.

The service gets the PATH of this shell and --daemon-config if it is given.`,
	RunE: func(cmd *cobra.Command, args []string) error {
		binary, _ := cmd.Flags().GetString("binary")
		return methods.InstallService(binary, viper.GetString("daemon-config"))
	},
}

var uninstallCmd = &cobra.Command{
	Use:   "uninstall",
	Short: "stop the daemon service and remove it",
	RunE: func(cmd *cobra.Command, args []string) error {
		return methods.UninstallService()
	},
}

var statusCmd = &cobra.Command{
	Use:   "status",
	Short: "show whether the daemon service is installed and running",
	RunE: func(cmd *cobra.Command, args []string) error {
		return methods.ServiceStatus(viper.GetString("daemon-config"))
	},
}

var tokenCmd = &cobra.Command{
	Use:   "token <name>",
	Short: "create a token for a remote client",
	Long: `Create a random token for a remote client. Give the token to the client;
add the printed entry to remote.tokens in the daemon configuration and restart the daemon.`,
	Args: cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		methods.PrintToken(args[0])
	},
}

func init() {
	daemonCmd.PersistentFlags().String("daemon-config", "", "path of the daemon configuration (default <user config dir>/monobuild/daemon.yaml)")
	if err := viper.BindPFlag("daemon-config", daemonCmd.PersistentFlags().Lookup("daemon-config")); err != nil {
		panic(err)
	}
	installCmd.Flags().String("binary", "", "path of monobuild for the service (default: this binary)")
	daemonCmd.AddCommand(installCmd, uninstallCmd, statusCmd, tokenCmd)
	rootCmd.AddCommand(daemonCmd)
}
