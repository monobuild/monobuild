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

// Package service installs the build daemon as a launchd user agent (macOS) or a systemd user service (Linux).
package service

import (
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
)

// Options describe the daemon service
type Options struct {
	Binary     string // Binary is the absolute path of monobuild
	ConfigPath string // ConfigPath is the daemon configuration; empty means the default path
	Path       string // Path is the PATH of the daemon process
}

// args returns the arguments after the binary
func (o Options) args() []string {
	args := []string{"daemon"}
	if o.ConfigPath != "" {
		args = append(args, "--daemon-config", o.ConfigPath)
	}
	return args
}

// ErrNotInstalled is returned by Uninstall if there is no service file
var ErrNotInstalled = errors.New("the daemon service is not installed")

// run executes a service manager command; tests replace it
var run = func(name string, args ...string) ([]byte, error) {
	return exec.Command(name, args...).CombinedOutput()
}

// writeFile writes content to path and creates its directory
func writeFile(path string, content []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, content, 0o644)
}

// exists reports whether the service file exists
func exists(path string) (bool, error) {
	_, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}
