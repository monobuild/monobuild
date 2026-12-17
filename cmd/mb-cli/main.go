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
	"strings"

	"github.com/monobuild/monobuild"
	"github.com/monobuild/monobuild/cmd/internal/methods"
	"github.com/monobuild/monobuild/scm"
	"go.livingit.de/reuse/flag"
)

const usage = `mb-cli runs the build configurations of a mono repository, here or on a monobuild daemon.

Usage:
  mb-cli [flags]                     run the build in the current directory (with -daemon: on the daemon)
  mb-cli init                        create a marker in the current directory
  mb-cli migrate                     convert the YAML markers below the current directory to JSON
  mb-cli artifact get <build-id>     download the artifacts of a daemon build (-output, -force)
  mb-cli watch scm                   build each new git commit in a clean checkout: with -daemon and the local
                                     daemon the daemon watches, else this command watches until Ctrl+C
  mb-cli watch scm stop              end the watch of the local daemon for the current directory
  mb-cli help                        show this help

Each flag can also come from an environment variable: the name in upper case with _ for -,
with the prefix MONOBUILD_CLI_ (for example MONOBUILD_CLI_LIMIT). A flag wins over its variable.
migrate is temporary: a later release removes it.
The token of a remote daemon comes only from MONOBUILD_CLI_DAEMON_TOKEN, or from the tokenFile of an entry in the
client configuration (-client-config), which lists the daemons that -daemon chooses from.
The daemon itself is the binary monobuild.

Flags:
`

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "Error:", err)
		os.Exit(1)
	}
}

func run() error {
	var o Options
	flag.SetEnvPrefix("MONOBUILD_CLI")
	flag.BoolVar(&o.NoParallelism, "no-parallelism", false, "disable parallel execution of steps")
	flag.BoolVar(&o.Quiet, "quiet", false, "do not show the header (name and version)")
	logLevel := flag.String("log-level", "warn", "log level: debug, info, warn or error; the log goes to stderr as JSON")
	flag.StringVar(&o.Marker, "marker", monobuild.DefaultMarkerName, "name of the marker file")
	flag.StringVar(&o.Limit, "limit", "", "build only this build configuration and its dependencies")
	flag.BoolVar(&o.NoMise, "no-mise", false, "do not install mise tools or add the mise environment")
	flag.StringVar(&o.MisePath, "mise-path", "", "path of the mise binary (default: mise from PATH if installed)")
	labels := flag.StringSlice("labels", nil, "labels of this host for a local build, comma separated; os:<GOOS> and arch:<GOARCH> are always there")
	flag.BoolVar(&o.SkipUnmet, "skip-unmet", false, "skip build configurations whose required labels the host lacks, and their dependents; default: an error before the build starts")
	flag.BoolVar(&o.Daemon, "daemon", false, "send the build to the daemon instead of running it here")
	flag.StringVar(&o.DaemonAddress, "daemon-address", "", "socket of the daemon or https URL of a remote daemon (default: $XDG_RUNTIME_DIR/monobuild.sock, else <user cache dir>/monobuild/monobuild.sock)")
	flag.StringVar(&o.ClientConfig, "client-config", "", "file with the daemons that -daemon chooses from when -daemon-address is not set (default: <user config dir>/monobuild/client.json if it exists)")
	flag.StringVar(&o.DaemonCA, "daemon-ca", "", "PEM file of the certificate authority of a remote daemon (default: the system roots)")
	output := flag.String("output", ".", "artifact get: directory for the artifacts")
	force := flag.Bool("force", false, "artifact get: overwrite existing files")
	interval := flag.Duration("watch-interval", scm.DefaultInterval, "watch scm: time between two looks at HEAD when this command watches; the daemon uses watch.interval")
	stdflag.Usage = func() { // reuse/flag calls the usage of the standard flag package
		fmt.Fprint(os.Stderr, usage)
		flag.PrintDefaults()
	}
	flag.Parse()
	o.DaemonToken = os.Getenv("MONOBUILD_CLI_DAEMON_TOKEN") // not a flag: other users can see command lines
	for _, label := range labels() {                        // "a, b" and "a,,b" work too
		if label = strings.TrimSpace(label); label != "" {
			o.Labels = append(o.Labels, label)
		}
	}

	if err := methods.ConfigureLogging(*logLevel); err != nil {
		return err
	}
	c := methods.Commands{Program: "mb-cli", Verbs: flag.GetVerbs()}
	return c.Run(map[string]any{
		"":        c.Without(0, func() error { return Run(o) }),
		"init":    c.Without(1, func() error { return CreateMarkerFile(o.Marker) }),
		"migrate": c.Without(1, func() error { return Migrate(o.Marker) }),
		"help":    c.Without(1, func() error { flag.Usage(); return nil }),
		"watch": map[string]any{
			"scm": map[string]any{
				"":     c.Without(2, func() error { return WatchSCM(o, *interval) }),
				"stop": c.Without(3, func() error { return WatchSCMStop(o) }),
			},
		},
		"artifact": map[string]any{
			"get": func(context.Context) error {
				args, err := c.Operands(2, "build-id")
				if err != nil {
					return err
				}
				return GetArtifacts(o, args[0], *output, *force)
			},
		},
	})
}
