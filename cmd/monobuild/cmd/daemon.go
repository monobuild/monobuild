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

func init() {
	daemonCmd.Flags().String("daemon-config", "", "path of the daemon configuration (default <user config dir>/monobuild/daemon.yaml)")
	if err := viper.BindPFlag("daemon-config", daemonCmd.Flags().Lookup("daemon-config")); err != nil {
		panic(err)
	}
	rootCmd.AddCommand(daemonCmd)
}
