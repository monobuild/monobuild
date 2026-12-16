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

// Package scm watches a git repository for new commits and makes clean checkouts of them.
package scm

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// DefaultInterval is the time between two looks at HEAD
const DefaultInterval = 5 * time.Second

// Head returns the commit that HEAD of the repository at dir points to
func Head(ctx context.Context, dir string) (string, error) {
	return git(ctx, dir, "rev-parse", "--verify", "HEAD^{commit}")
}

// Watch calls onCommit with each new HEAD commit of the repository at dir until ctx ends; it looks every interval.
// It returns the HEAD at the start, or an error if dir has no commit; a failed look later goes to onError.
func Watch(ctx context.Context, dir string, interval time.Duration, onCommit func(commit string), onError func(error)) (string, error) {
	head, err := Head(ctx, dir)
	if err != nil {
		return "", err
	}
	go func() {
		last := head
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
			commit, err := Head(ctx, dir)
			switch {
			case ctx.Err() != nil:
				return
			case err != nil:
				onError(err)
			case commit != last:
				last = commit
				onCommit(commit)
			}
		}
	}()
	return head, nil
}

// Checkout makes a clean copy of commit of the repository that contains dir, in a new temporary folder.
// It returns the folder in the copy that matches dir, and a function that removes the copy.
// The copy shares the objects of the repository (git clone --shared), so it is fast and small.
// shortcut: submodules and git LFS files are not checked out; add them when a project needs them.
func Checkout(ctx context.Context, dir, commit string) (string, func(), error) {
	top, err := git(ctx, dir, "rev-parse", "--show-toplevel")
	if err != nil {
		return "", nil, err
	}
	rel, err := relative(top, dir)
	if err != nil {
		return "", nil, err
	}
	tmp, err := os.MkdirTemp("", "monobuild-commit-")
	if err != nil {
		return "", nil, err
	}
	remove := func() { _ = os.RemoveAll(tmp) }
	src := filepath.Join(tmp, "src")
	if _, err := git(ctx, tmp, "clone", "--quiet", "--shared", "--no-checkout", top, src); err != nil {
		remove()
		return "", nil, err
	}
	if _, err := git(ctx, src, "-c", "advice.detachedHead=false", "checkout", "--quiet", "--detach", commit); err != nil {
		remove()
		return "", nil, err
	}
	work := filepath.Join(src, rel)
	if info, err := os.Stat(work); err != nil || !info.IsDir() {
		remove()
		return "", nil, fmt.Errorf("commit %s has no folder %s", commit, filepath.ToSlash(rel))
	}
	return work, remove, nil
}

// relative returns dir relative to top, both without symbolic links
func relative(top, dir string) (string, error) {
	top, err := filepath.EvalSymlinks(top)
	if err != nil {
		return "", err
	}
	if dir, err = filepath.EvalSymlinks(dir); err != nil {
		return "", err
	}
	return filepath.Rel(top, dir)
}

// git runs git in dir and returns its trimmed output; the error contains what git wrote to stderr
func git(ctx context.Context, dir string, args ...string) (string, error) {
	var stdout, stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("git %s in %s: %w: %s", args[0], dir, err, strings.TrimSpace(stderr.String()))
	}
	return strings.TrimSpace(stdout.String()), nil
}
