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
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
)

// Stage is a build stage containing only independent build configurations
type Stage struct {
	Label          string
	Configurations []*BuildConfiguration
	Log            *slog.Logger

	build *MonoBuild // build has the settings for the commands
}

// The String method is used to print values passed as an operand
// to any format that accepts a string or to an unformatted printer
// such as Print.
func (stage *Stage) String() string {
	return fmt.Sprintf("%s - %d build configurations", stage.Label, len(stage.Configurations))
}

// Execute runs the content of a stage
func (stage *Stage) Execute(ctx context.Context, disableParallelism bool) error {
	if err := stage.executeSync(ctx, disableParallelism); err != nil || disableParallelism {
		return err
	}
	return stage.executeAsync(ctx)
}

// executeSync runs all configurations that are not allowed to run in parallel and stops at the first error
func (stage *Stage) executeSync(ctx context.Context, all bool) error {
	log := stage.Log.With("method", "executeSync")

	for _, cfg := range stage.Configurations {
		if all || !cfg.Parallel {
			log.Info("working on configuration", "configuration", cfg.String())
			if err := cfg.run(ctx, stage); err != nil {
				return err
			}
		}
	}
	return nil
}

// executeAsync runs all configurations that are allowed to run in parallel and returns all errors
func (stage *Stage) executeAsync(ctx context.Context) error {
	log := stage.Log.With("method", "executeAsync")

	var wg sync.WaitGroup
	errs := make([]error, len(stage.Configurations))
	for i, cfg := range stage.Configurations {
		if cfg.Parallel {
			log.Info("working on configuration in parallel", "configuration", cfg.String())
			wg.Go(func() { errs[i] = cfg.run(ctx, stage) })
		}
	}
	wg.Wait()
	return errors.Join(errs...)
}
