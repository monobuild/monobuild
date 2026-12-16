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

// Package ignore applies .monobuildignore files.
package ignore

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
)

// File is the name of the files that leave files out, in gitignore syntax
const File = ".monobuildignore"

// Filter leaves out the paths below dir (relative, with slashes) that File files match; without a File among the
// paths it returns them as they are. Git reads the syntax; its exclude rules skip
// tracked files, so it lists the files of dir with a temporary empty repository, where no file is tracked.
// The error says that git is needed if it is not installed.
func Filter(dir string, paths []string) ([]string, error) {
	if !slices.ContainsFunc(paths, func(p string) bool { return p == File || strings.HasSuffix(p, "/"+File) }) {
		return paths, nil
	}
	gitDir, err := os.MkdirTemp("", "monobuild-ignore")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(gitDir)
	git := func(args ...string) ([]byte, error) {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		// only the File files count, not the git configuration of the user
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1")
		out, err := cmd.Output()
		if exit, ok := errors.AsType[*exec.ExitError](err); ok {
			err = fmt.Errorf("%w: %s", err, bytes.TrimSpace(exit.Stderr))
		}
		return out, err
	}
	if _, err := git("init", "-q", "--bare", gitDir); err != nil {
		return nil, fmt.Errorf("%s needs git: %w", File, err)
	}
	out, err := git("--git-dir="+gitDir, "--work-tree="+dir, "ls-files", "--others", "--exclude-per-directory="+File, "-z")
	if err != nil {
		return nil, fmt.Errorf("%s: git ls-files: %w", File, err)
	}
	allowed := make(map[string]bool)
	for path := range bytes.SplitSeq(out, []byte{0}) {
		allowed[string(path)] = true
	}
	return slices.DeleteFunc(paths, func(p string) bool { return !allowed[p] }), nil
}
