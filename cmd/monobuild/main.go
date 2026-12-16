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
	"errors"
	stdflag "flag"
	"fmt"
	"os"
	"strings"

	"github.com/monobuild/monobuild"
	"github.com/monobuild/monobuild/cmd/monobuild/methods"
	"go.livingit.de/reuse/flag"
)

const usage = `monobuild runs the build configurations of a mono repository.

Usage:
  monobuild [flags]                     run the build in the current directory
  monobuild init                        create a marker in the current directory
  monobuild migrate                     convert the YAML markers below the current directory to JSON
  monobuild artifact get <build-id>     download the artifacts of a daemon build (-output, -force)
  monobuild daemon                      run the build daemon in the foreground until SIGINT or SIGTERM
  monobuild daemon install              install the daemon as a user service and start it (-binary)
  monobuild daemon uninstall            stop the daemon service and remove it
  monobuild daemon status               show whether the daemon service is installed and running
  monobuild daemon token <name>         create a token for a remote client
  monobuild daemon migrate              convert the YAML daemon configuration to JSON (daemon.yaml or -daemon-config)
  monobuild help                        show this help

Each flag can also come from an environment variable: the name in upper case with _ for -,
with the prefix MONOBUILD_CLI_ (for example MONOBUILD_CLI_LIMIT), and MONOBUILD_SERVER_ for
-daemon-config and -binary (MONOBUILD_SERVER_DAEMON_CONFIG). A flag wins over its variable.
migrate and daemon migrate are temporary: a later release removes them.
The token of a remote daemon comes only from MONOBUILD_CLI_DAEMON_TOKEN.

Flags:
`

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "Error:", err)
		os.Exit(1)
	}
}

func run() error {
	var o methods.Options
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
	flag.StringVar(&o.DaemonCA, "daemon-ca", "", "PEM file of the certificate authority of a remote daemon (default: the system roots)")
	output := flag.String("output", ".", "artifact get: directory for the artifacts")
	force := flag.Bool("force", false, "artifact get: overwrite existing files")
	flag.SetEnvPrefix("MONOBUILD_SERVER")
	daemonConfig := flag.String("daemon-config", "", "daemon: path of the daemon configuration (default <user config dir>/monobuild/daemon.json)")
	binary := flag.String("binary", "", "daemon install: path of monobuild for the service (default: this binary)")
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
	verbs := flag.GetVerbs()
	// operands returns the verbs after the n verbs of the command; RunVerbs ignores them
	operands := func(n int, names ...string) ([]string, error) {
		if rest := verbs[n:]; len(rest) == len(names) {
			return rest, nil
		}
		if len(names) == 0 {
			return nil, fmt.Errorf("%s: unexpected arguments %q", strings.Join(verbs[:n], " "), verbs[n:])
		}
		return nil, fmt.Errorf("usage: monobuild %s <%s>", strings.Join(verbs[:n], " "), strings.Join(names, "> <"))
	}
	without := func(n int, fn func() error) func(context.Context) error {
		return func(context.Context) error {
			if _, err := operands(n); err != nil {
				return err
			}
			return fn()
		}
	}
	err := flag.RunVerbs(context.Background(), map[string]any{
		"":        without(0, func() error { return methods.Run(o) }),
		"init":    without(1, func() error { return methods.CreateMarkerFile(o.Marker) }),
		"migrate": without(1, func() error { return methods.Migrate(o.Marker) }),
		"help":    without(1, func() error { flag.Usage(); return nil }),
		"artifact": map[string]any{
			"get": func(context.Context) error {
				args, err := operands(2, "build-id")
				if err != nil {
					return err
				}
				return methods.GetArtifacts(o, args[0], *output, *force)
			},
		},
		"daemon": map[string]any{
			"":          without(1, func() error { return methods.RunDaemon(*daemonConfig) }),
			"install":   without(2, func() error { return methods.InstallService(*binary, *daemonConfig) }),
			"uninstall": without(2, methods.UninstallService),
			"status":    without(2, func() error { return methods.ServiceStatus(*daemonConfig) }),
			"migrate":   without(2, func() error { return methods.MigrateDaemonConfig(*daemonConfig) }),
			"token": func(context.Context) error {
				args, err := operands(2, "name")
				if err != nil {
					return err
				}
				methods.PrintToken(args[0])
				return nil
			},
		},
	}, verbs)
	var unknown *flag.UnknownVerbError
	switch {
	case errors.As(err, &unknown) && len(unknown.Suggestions) > 0:
		return fmt.Errorf("%w; did you mean %s? (monobuild help)", err, strings.Join(unknown.Suggestions, ", "))
	case errors.Is(err, flag.ErrUnknownVerb), errors.Is(err, flag.ErrNoDefaultRunner), errors.Is(err, flag.ErrNothingToRun):
		return fmt.Errorf("%w (monobuild help)", err)
	}
	return err
}
