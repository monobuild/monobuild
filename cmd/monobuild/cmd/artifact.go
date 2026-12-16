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
)

var artifactCmd = &cobra.Command{
	Use:   "artifact",
	Short: "work with the artifacts of daemon builds",
}

var artifactGetCmd = &cobra.Command{
	Use:   "get <build-id>",
	Short: "download all artifacts of a build",
	Long: `Download all artifacts of a build from the daemon (--daemon-address) into --output.
The files keep their paths relative to the workspace. An existing file is not overwritten unless --force is given.`,
	Args: cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		output, _ := cmd.Flags().GetString("output")
		force, _ := cmd.Flags().GetBool("force")
		return methods.GetArtifacts(args[0], output, force)
	},
}

func init() {
	artifactGetCmd.Flags().String("output", ".", "directory for the artifacts")
	artifactGetCmd.Flags().Bool("force", false, "overwrite existing files")
	artifactCmd.AddCommand(artifactGetCmd)
	rootCmd.AddCommand(artifactCmd)
}
