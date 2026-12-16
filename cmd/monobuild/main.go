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

package main

import (
	"context"
	stdflag "flag"
	"fmt"
	"os"

	"github.com/monobuild/monobuild/cmd/internal/methods"
	"go.livingit.de/reuse/flag"
)

const usage = `monobuild is the build daemon; the client is the binary mb-cli.

Usage:
  monobuild [flags]           run the daemon in the foreground until SIGINT or SIGTERM
  monobuild install           install the daemon as a user service and start it (-binary)
  monobuild uninstall         stop the daemon service and remove it
  monobuild status            show whether the daemon service is installed and running
  monobuild token <name>      create a token for a remote client
  monobuild migrate           convert the YAML daemon configuration to JSON (daemon.yaml or -daemon-config)
  monobuild help              show this help

Each flag can also come from an environment variable: the name in upper case with _ for -,
with the prefix MONOBUILD_SERVER_ (for example MONOBUILD_SERVER_DAEMON_CONFIG). A flag wins
over its variable. migrate is temporary: a later release removes it.

Flags:
`

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "Error:", err)
		os.Exit(1)
	}
}

func run() error {
	flag.SetEnvPrefix("MONOBUILD_SERVER")
	daemonConfig := flag.String("daemon-config", "", "path of the daemon configuration (default <user config dir>/monobuild/daemon.json)")
	binary := flag.String("binary", "", "install: path of monobuild for the service (default: this binary)")
	stdflag.Usage = func() { // reuse/flag calls the usage of the standard flag package
		fmt.Fprint(os.Stderr, usage)
		flag.PrintDefaults()
	}
	flag.Parse()

	// the daemon sets the level from logLevel in its configuration; the other commands log only warnings
	if err := methods.ConfigureLogging("warn"); err != nil {
		return err
	}
	c := methods.Commands{Program: "monobuild", Verbs: flag.GetVerbs()}
	return c.Run(map[string]any{
		"":          c.Without(0, func() error { return methods.RunDaemon(*daemonConfig) }),
		"install":   c.Without(1, func() error { return methods.InstallService(*binary, *daemonConfig) }),
		"uninstall": c.Without(1, methods.UninstallService),
		"status":    c.Without(1, func() error { return methods.ServiceStatus(*daemonConfig) }),
		"migrate":   c.Without(1, func() error { return methods.MigrateDaemonConfig(*daemonConfig) }),
		"help":      c.Without(1, func() error { flag.Usage(); return nil }),
		"token": func(context.Context) error {
			args, err := c.Operands(1, "name")
			if err != nil {
				return err
			}
			methods.PrintToken(args[0])
			return nil
		},
	})
}
