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

// Package mise installs the tools of mise configurations for build configurations and adds the mise environment.
package mise

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os/exec"
	"slices"
	"strings"
	"sync"

	"github.com/monobuild/monobuild"
)

// Tools runs mise for the build configurations of one build
type Tools struct {
	Output  func(configuration *monobuild.BuildConfiguration) io.Writer // Output returns the writer for the output of mise install; nil discards it
	NoColor bool                                                        // NoColor turns off colors in the output of mise install, for output that is not a terminal

	binary string
	mu     sync.Mutex                   // mu allows one mise process at a time: parallel installs of the same tool conflict
	envs   map[string]map[string]string // envs caches the mise environment per directory
}

// New returns Tools for the mise binary; an empty binary means mise from PATH
func New(binary string) (*Tools, error) {
	path, err := exec.LookPath(cmp.Or(binary, "mise"))
	if err != nil {
		return nil, err
	}
	return &Tools{binary: path, envs: make(map[string]map[string]string)}, nil
}

// Prepare installs the tools for the directory of the configuration and adds the mise environment to env.
// It has the signature of monobuild.MonoBuild.Prepare.
func (t *Tools) Prepare(ctx context.Context, configuration *monobuild.BuildConfiguration, env []string) ([]string, error) {
	t.mu.Lock()
	defer t.mu.Unlock()

	dir := configuration.Directory()
	vars, ok := t.envs[dir]
	if !ok {
		// mise install trusts the config automatically; mise env fails for an untrusted config, so it runs first.
		// Without CI: mise trusts every config when CI is set, and the daemon sets CI=true for the builds.
		// The calls after the check get CI, so that mise configs can use it.
		noCI := slices.DeleteFunc(slices.Clone(env), func(kv string) bool { return strings.HasPrefix(kv, "CI=") })
		if _, err := t.run(ctx, dir, noCI, nil, "env", "--json"); err != nil {
			return nil, err
		}
		// only when a tool is missing: mise install lists every tool, also the global ones, each time.
		// Any error, also of an old mise without the flag, leads to mise install, which reports it.
		if _, err := t.run(ctx, dir, env, nil, "install", "--dry-run-code"); err != nil {
			var output io.Writer
			if t.Output != nil {
				output = t.Output(configuration)
			}
			installEnv := env
			if t.NoColor {
				installEnv = append(slices.Clip(env), "NO_COLOR=1")
			}
			if _, err := t.run(ctx, dir, installEnv, output, "install"); err != nil {
				return nil, err
			}
		}
		out, err := t.run(ctx, dir, env, nil, "env", "--json")
		if err != nil {
			return nil, err
		}
		if err := json.Unmarshal(out, &vars); err != nil {
			return nil, fmt.Errorf("mise env in %q: %w", dir, err)
		}
		t.envs[dir] = vars
	}

	env = slices.Clip(env) // append must not write into the caller's slice
	for k, v := range vars {
		env = append(env, k+"="+v)
	}
	return env, nil
}

// run executes mise in dir without input and returns its output; the error contains the mise error output
func (t *Tools) run(ctx context.Context, dir string, env []string, stderr io.Writer, args ...string) ([]byte, error) {
	var errOut bytes.Buffer
	cmd := exec.CommandContext(ctx, t.binary, args...)
	cmd.Dir, cmd.Env = dir, env
	cmd.Stderr = &errOut
	if stderr != nil {
		cmd.Stderr = io.MultiWriter(&errOut, stderr)
	}
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("mise %s in %q: %w: %s", strings.Join(args, " "), dir, err, strings.TrimSpace(errOut.String()))
	}
	return out, nil
}
