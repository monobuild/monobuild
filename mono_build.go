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
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/monobuild/monobuild/internal/ignore"
)

// DefaultMarkerName is the name of the file with the build configuration if not set otherwise
const DefaultMarkerName = ".MONOBUILD"

type (
	// MonoBuild contains all data required to run the program
	MonoBuild struct {
		log            *slog.Logger                   // base logging facility
		stages         []*Stage                       // build stages are stored here
		baseDirectory  string                         // baseDirectory determines the root from where to scan
		configurations map[string]*BuildConfiguration // configurations all found configurations
		ready          bool                           // ready denotes whether the setup is done

		DisableParallelism bool   // DisableParallelism can be used to run build independently of markers
		MarkerName         string // MarkerName is the name of the file with the build configuration

		Labels []string // Labels are the labels of this host; NewMonoBuild sets HostLabels()
		// Hosts are the label sets of the hosts that Execute sends configurations to; if it is not nil, a configuration
		// needs one host with all its required labels, and Labels is not used
		Hosts     [][]string
		SkipUnmet bool // SkipUnmet skips the configurations whose requirements this host does not meet, instead of an error in Setup

		// SkipDependencies limits Setup to the limit configuration itself: its dependencies are skipped, as if they ran before
		SkipDependencies bool

		Stdin  io.Reader // Stdin is the input of the commands; nil means os.Stdin; use an *os.File (os.DevNull for no input): all commands share it
		Stdout io.Writer // Stdout receives the output of the commands; nil means os.Stdout; parallel configurations write at the same time
		Stderr io.Writer // Stderr receives the errors of the commands; nil means os.Stderr; parallel configurations write at the same time

		// Prepare is called before the commands of a build configuration run, also at the same time for parallel configurations.
		// It gets the environment of the process and returns the environment for the commands; the marker variables are added after it.
		Prepare func(ctx context.Context, configuration *BuildConfiguration, env []string) ([]string, error)

		// OnEvent receives progress events, also at the same time for parallel configurations
		OnEvent func(Event)

		// Output returns the writers for the commands of one configuration; if it is set, Stdout and Stderr are not used
		Output func(configuration *BuildConfiguration) (stdout, stderr io.Writer)

		// Execute runs a configuration in place of Prepare and the commands, for example on another host; it gets the
		// writers of Output, else Stdout and Stderr
		Execute func(ctx context.Context, configuration *BuildConfiguration, stdout, stderr io.Writer) error
	}
)

// NewMonoBuild creates an empty mono build runner
func NewMonoBuild(baseDir string) *MonoBuild {
	return &MonoBuild{
		log:            slog.With("package", "monobuild"),
		baseDirectory:  baseDir,
		configurations: make(map[string]*BuildConfiguration),
		MarkerName:     DefaultMarkerName,
		Labels:         HostLabels(),
	}
}

// walk iterates through sub directories looking for marker files; it leaves out those that .monobuildignore files match
func (c *MonoBuild) walk() error {
	if c.MarkerName == "" {
		return errors.New("marker name is empty")
	}
	log := c.log.With("method", "walk")
	var paths []string // paths are the markers and the ignore files, relative to the base directory, with slashes
	err := filepath.WalkDir(c.baseDirectory, func(path string, d fs.DirEntry, err error) error {
		if err != nil || (d.IsDir() || d.Name() != c.MarkerName && d.Name() != ignore.File) {
			return err
		}
		rel, err := filepath.Rel(c.baseDirectory, path)
		paths = append(paths, filepath.ToSlash(rel))
		return err
	})
	if err != nil {
		return err
	}
	if paths, err = ignore.Filter(c.baseDirectory, paths); err != nil {
		return err
	}
	for _, rel := range paths {
		if path.Base(rel) != c.MarkerName {
			continue
		}
		marker := filepath.Join(c.baseDirectory, filepath.FromSlash(rel))
		content, err := os.ReadFile(marker)
		if err != nil {
			return err
		}
		log.Info("build configuration found", "marker", marker)
		var bc BuildConfiguration
		if err := json.Unmarshal(content, &bc); err != nil {
			if !bytes.HasPrefix(bytes.TrimSpace(content), []byte("{")) {
				return fmt.Errorf("%s: a marker is JSON now; convert YAML markers with `mb-cli migrate`: %w", marker, err)
			}
			return fmt.Errorf("%s: %w", marker, err)
		}
		bc.SetDirectory(filepath.Dir(marker))
		if err := c.AddBuildConfiguration(&bc); err != nil {
			return fmt.Errorf("%s: %w", marker, err)
		}
	}
	return nil
}

// Setup calculates the stages with assigned build configurations
func (c *MonoBuild) Setup(limitTo string) error {
	log := c.log.With("method", "Setup")
	log.Debug("setup", "configurations", len(c.configurations))

	c.stages = nil
	c.ready = false
	if err := c.createStages(); err != nil {
		return err
	}

	if limitTo != "" {
		if _, ok := c.configurations[limitTo]; !ok {
			return fmt.Errorf("unknown build configuration %q", limitTo)
		}
		log.Info("limiting to configuration", "configuration", limitTo)
	}
	for _, cfg := range c.configurations {
		cfg.skip = limitTo != ""
	}
	switch {
	case limitTo != "" && c.SkipDependencies:
		c.configurations[limitTo].skip = false
	case limitTo != "":
		c.enable(limitTo)
	}
	if err := c.checkRequirements(); err != nil {
		return err
	}

	c.ready = true
	return nil
}

// enable marks a configuration and all its dependencies to run; createStages has rejected cycles and unknown labels
func (c *MonoBuild) enable(label string) {
	cfg := c.configurations[label]
	if !cfg.skip {
		return
	}
	cfg.skip = false
	for _, dependency := range cfg.Dependencies {
		c.enable(dependency)
	}
}

// Run executes the build configurations
func (c *MonoBuild) Run() error {
	return c.RunContext(context.Background())
}

// RunContext executes the build configurations; cancelling ctx stops the running commands
func (c *MonoBuild) RunContext(ctx context.Context) error {
	log := c.log.With("method", "Run")
	log.Debug("running", "configurations", len(c.configurations))

	if !c.ready {
		return errors.New("setup not done")
	}

	c.printStageInformation(log)
	for _, stage := range c.stages {
		if err := ctx.Err(); err != nil {
			return err
		}
		c.emit(Event{Type: EventStageStarted, Stage: stage.Label})
		if err := stage.Execute(ctx, c.DisableParallelism); err != nil {
			return fmt.Errorf("%s: %w", stage.Label, errors.Join(err, ctx.Err()))
		}
	}
	return nil
}

// printStageInformation prints out some debug information about stages
func (c *MonoBuild) printStageInformation(log *slog.Logger) {
	for _, stage := range c.stages {
		log.Debug("stage", "stage", stage.String())
		for _, cfg := range stage.Configurations {
			log.Debug("configuration of the stage", "stage", stage.Label, "configuration", cfg.String())
		}
	}
}

// Stages returns the stages that Setup calculated; do not change them
func (c *MonoBuild) Stages() []*Stage {
	return slices.Clone(c.stages)
}

// LoadConfigurations scans the directory tree for build configurations
func (c *MonoBuild) LoadConfigurations() error {
	c.log.Debug("loading configurations from the file system", "method", "LoadConfigurations")
	return c.walk()
}

// createStages builds stages from build configurations; a stage holds configurations whose dependencies are in earlier stages
func (c *MonoBuild) createStages() error {
	log := c.log.With("method", "createStages")
	pending := slices.Sorted(maps.Keys(c.configurations))
	done := make(map[string]bool)
	for len(pending) > 0 {
		stage := &Stage{Label: fmt.Sprintf("Stage %d", len(c.stages)), Log: c.log, build: c}
		log.Info("creating stage", "stage", stage.Label)
		var rest []string
		for _, label := range pending {
			cfg := c.configurations[label]
			if slices.ContainsFunc(cfg.Dependencies, func(dependency string) bool { return !done[dependency] }) {
				rest = append(rest, label)
				continue
			}
			stage.Configurations = append(stage.Configurations, cfg)
		}
		if len(stage.Configurations) == 0 {
			return fmt.Errorf("unknown or circular dependencies in: %s", strings.Join(rest, ", "))
		}
		for _, cfg := range stage.Configurations {
			done[cfg.Label] = true
		}
		c.stages = append(c.stages, stage)
		pending = rest
	}
	return nil
}

// AddBuildConfiguration allows adding a build configuration from code
func (c *MonoBuild) AddBuildConfiguration(configuration *BuildConfiguration) error {
	c.log.Debug("adding configuration to list", "method", "AddBuildConfiguration")

	if configuration.Label == "" {
		return errors.New("build configuration has no label")
	}
	if slices.ContainsFunc(configuration.Requires, func(label string) bool { return strings.TrimSpace(label) != label || label == "" }) {
		return fmt.Errorf("build configuration %q: a required label is empty or has spaces around it", configuration.Label)
	}
	if configuration.Loops != nil {
		values := configuration.Loops.Values
		if len(values) == 0 {
			return fmt.Errorf("%s: loops.values must not be empty", configuration)
		}
		for i, value := range values {
			if strings.ContainsRune(value, 0) {
				return fmt.Errorf("%s: loops.values[%d] contains a NUL", configuration, i)
			}
		}
	}
	if _, ok := c.configurations[configuration.Label]; ok {
		return fmt.Errorf("label %q is not unique", configuration.Label)
	}

	c.configurations[configuration.Label] = configuration
	return nil
}
