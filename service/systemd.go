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

package service

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"text/template"
)

const systemdUnit = "monobuild.service"

var unitTemplate = template.Must(template.New("unit").Funcs(template.FuncMap{"exec": execQuote, "env": envQuote}).Parse(`[Unit]
Description=monobuild build daemon

[Service]
ExecStart={{ exec .Binary }}{{ range .Args }} {{ exec . }}{{ end }}
Environment={{ env (print "PATH=" .Path) }}
Restart=on-failure

[Install]
WantedBy=default.target
`))

// envQuote quotes a value for systemd; % starts a specifier
func envQuote(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`, `%`, `%%`).Replace(s) + `"`
}

// execQuote quotes an ExecStart argument; there $ also starts a variable
func execQuote(s string) string {
	return envQuote(strings.ReplaceAll(s, "$", "$$"))
}

func systemdPath() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "systemd", "user", systemdUnit), nil
}

func renderUnit(o Options) ([]byte, error) {
	var b bytes.Buffer
	err := unitTemplate.Execute(&b, struct {
		Options
		Args []string
	}{o, o.args()})
	return b.Bytes(), err
}

func systemctl(args ...string) error {
	out, err := run("systemctl", append([]string{"--user"}, args...)...)
	if err != nil {
		return fmt.Errorf("systemctl --user %s: %w: %s", strings.Join(args, " "), err, bytes.TrimSpace(out))
	}
	return nil
}

// installSystemd writes the unit, enables it and restarts the daemon
func installSystemd(o Options) (string, error) {
	unit, err := systemdPath()
	if err != nil {
		return "", err
	}
	content, err := renderUnit(o)
	if err != nil {
		return "", err
	}
	if err := writeFile(unit, content); err != nil {
		return "", err
	}
	for _, args := range [][]string{{"daemon-reload"}, {"enable", systemdUnit}, {"restart", systemdUnit}} {
		if err := systemctl(args...); err != nil {
			return "", err
		}
	}
	return unit, nil
}

func uninstallSystemd() error {
	unit, err := systemdPath()
	if err != nil {
		return err
	}
	if ok, err := exists(unit); err != nil || !ok {
		return cmpErr(err, ErrNotInstalled)
	}
	if err := systemctl("disable", "--now", systemdUnit); err != nil {
		return err
	}
	if err := os.Remove(unit); err != nil {
		return err
	}
	return systemctl("daemon-reload")
}

func statusSystemd() (string, error) {
	unit, err := systemdPath()
	if err != nil {
		return "", err
	}
	if ok, err := exists(unit); err != nil || !ok {
		return "not installed", err
	}
	out, _ := run("systemctl", "--user", "is-active", systemdUnit) // a non-zero exit only means not active
	return "installed, " + strings.TrimSpace(string(out)), nil
}
