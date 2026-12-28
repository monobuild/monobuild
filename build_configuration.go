// Copyright © 2026 Sascha Andres <monobuild@sascha.livingit.de>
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

package monobuild

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"mvdan.cc/sh/v3/interp"
	"mvdan.cc/sh/v3/syntax"
)

// BuildLoop holds the ordered inputs for repeated runs of a marker.
type BuildLoop struct {
	Values []string `json:"values"`
}

// BuildConfiguration contains information about how to build the software
type BuildConfiguration struct {
	Commands     []string          `json:"commands"`     // Command is the command to run
	Environment  map[string]string `json:"environment"`  // A list of environment variables to add to the env of the forked process
	Label        string            `json:"label"`        // Label is the name of the build configuration
	Dependencies []string          `json:"dependencies"` // A list of dependencies to other build configurations
	Parallel     bool              `json:"parallel"`     // Parallel determines whether build configuration is allowed to run in parallel
	Artifacts    []string          `json:"artifacts"`    // Artifacts are glob patterns of files to keep, relative to the directory; the daemon keeps them
	Requires     []string          `json:"requires"`     // Requires are labels that the host must all have, for example os:darwin or xcode

	Loops *BuildLoop `json:"loops,omitempty"` // Optional ordered repetitions, with each item available as MONOBUILD_ITEM

	directory string `json:"-"` // directory is used to store the directory of the build configuration
	skip      bool   `json:"-"` // skip is a flag to skip configuration based on the limit flag
	unmet     string `json:"-"` // unmet is why the configuration cannot run on this host; empty if it can
}

// The String method is used to print values passed as an operand
// to any format that accepts a string or to an unformatted printer
// such as Print.
func (configuration *BuildConfiguration) String() string {
	return fmt.Sprintf("build configuration `%s`", configuration.Label)
}

// SetDirectory stores the directory of the build configuration
func (configuration *BuildConfiguration) SetDirectory(path string) {
	configuration.directory = path
}

// Directory returns the directory of the build configuration; empty means the current directory
func (configuration *BuildConfiguration) Directory() string {
	return configuration.directory
}

// Skipped reports whether Setup excluded the configuration because of the limit
func (configuration *BuildConfiguration) Skipped() bool {
	return configuration.skip
}

// Unmet returns why the configuration cannot run on this host, for example "missing labels xcode"; empty if it can
func (configuration *BuildConfiguration) Unmet() string {
	return configuration.unmet
}

// run executes the commands of a configuration and stops at the first error
func (configuration *BuildConfiguration) run(ctx context.Context, stage *Stage) (err error) {
	log := stage.Log.With("method", "run")
	build := stage.build
	event := Event{Stage: stage.Label, Configuration: configuration.Label}

	if configuration.skip {
		log.Info("configuration will be skipped", "configuration", configuration.String())
		event.Type = EventConfigurationSkipped
		build.emit(event)
		return nil
	}
	if configuration.unmet != "" {
		log.Info("configuration cannot run on this host", "configuration", configuration.String(), "reason", configuration.unmet)
		event.Type, event.Err = EventConfigurationUnmet, errors.New(configuration.unmet)
		build.emit(event)
		return nil
	}

	event.Type = EventConfigurationStarted
	build.emit(event)
	defer func() {
		event.Type, event.Err = EventConfigurationFinished, err
		build.emit(event)
	}()

	stdout := cmp.Or[io.Writer](build.Stdout, os.Stdout)
	stderr := cmp.Or[io.Writer](build.Stderr, os.Stderr)
	if build.Output != nil {
		stdout, stderr = build.Output(configuration)
	}
	if build.Execute != nil {
		return build.Execute(ctx, configuration, stdout, stderr)
	}
	base := os.Environ()
	if build.Prepare != nil {
		if base, err = build.Prepare(ctx, configuration, base); err != nil {
			return fmt.Errorf("%s: prepare: %w", configuration, err)
		}
	}
	stdin := cmp.Or[io.Reader](build.Stdin, os.Stdin)
	runCommands := func(overrides ...string) error {
		env := configuration.environment(base, overrides...)
		for _, cmd := range configuration.Commands {
			log.Debug("about to run", "command", cmd)
			file, err := syntax.NewParser().Parse(strings.NewReader(cmd), "")
			if err != nil {
				return fmt.Errorf("%s: parse %q: %w", configuration, cmd, err)
			}
			r, err := interp.New(interp.Env(env), interp.StdIO(stdin, stdout, stderr), interp.Dir(configuration.directory))
			if err != nil {
				return fmt.Errorf("%s: %w", configuration, err)
			}
			if err := r.Run(ctx, file); err != nil {
				return fmt.Errorf("%s: run %q: %w", configuration, cmd, err)
			}
		}
		return nil
	}
	if configuration.Loops == nil {
		return runCommands()
	}
	for i, value := range configuration.Loops.Values {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := runCommands("MONOBUILD_ITEM=" + value); err != nil {
			return fmt.Errorf("loop iteration %d: %w", i+1, err)
		}
	}
	return nil
}
