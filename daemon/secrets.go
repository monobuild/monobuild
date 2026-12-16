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

package daemon

import (
	"bufio"
	"bytes"
	"cmp"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// maxPendingLine is the longest unfinished line that output keeps back for masking
const maxPendingLine = 64 << 10

var envName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// secretsFor reads the env files of the secrets entries that match the workspace of b
func (s *Server) secretsFor(b *build) (env, values []string, err error) {
	path := b.info.Workspace.Path
	for _, entry := range s.cfg.Secrets {
		if entry.Client != b.info.Client || !samePath(entry.Path, path, b.info.Workspace.Type) {
			continue
		}
		e, v, err := readEnvFile(entry.File)
		if err != nil {
			return nil, nil, fmt.Errorf("secrets: %w", err)
		}
		env, values = append(env, e...), append(values, v...)
	}
	return env, values, nil
}

// samePath compares a configured path with a workspace path; a local path was resolved, so the configured one is too
func samePath(configured, workspace, workspaceType string) bool {
	if configured == workspace {
		return true
	}
	if workspaceType != WorkspaceLocalPath {
		return false
	}
	resolved, err := filepath.EvalSymlinks(configured)
	return err == nil && resolved == workspace
}

// readEnvFile reads KEY=VALUE lines; empty lines and lines that start with # are ignored, values are taken as they are
// readPrivateFile reads a file that only its owner may read
func readPrivateFile(path string) ([]byte, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if info.Mode().Perm()&0o077 != 0 {
		return nil, fmt.Errorf("%s: other users can read it: run chmod 600 %s", path, path)
	}
	return os.ReadFile(path)
}

func readEnvFile(path string) (env, values []string, err error) {
	content, err := readPrivateFile(path)
	if err != nil {
		return nil, nil, err
	}
	scanner := bufio.NewScanner(bytes.NewReader(content))
	for n := 1; scanner.Scan(); n++ {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok || !envName.MatchString(key) {
			return nil, nil, fmt.Errorf("%s:%d: must be KEY=VALUE", path, n) // the line itself can be a secret
		}
		env = append(env, key+"="+value)
		if value != "" {
			values = append(values, value)
		}
	}
	return env, values, scanner.Err()
}

// newMasker returns a replacer that hides the values; longer values first, so that a value inside another is not shown in part
func newMasker(values []string) *strings.Replacer {
	if len(values) == 0 {
		return nil
	}
	values = slices.Clone(values)
	slices.SortFunc(values, func(a, b string) int { return cmp.Compare(len(b), len(a)) })
	pairs := make([]string, 0, 2*len(values))
	for _, v := range values {
		pairs = append(pairs, v, "***")
	}
	return strings.NewReplacer(pairs...)
}
