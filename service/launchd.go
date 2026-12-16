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
	"encoding/xml"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"text/template"
	"time"
)

const launchdLabel = "com.github.monobuild.daemon"

var plistTemplate = template.Must(template.New("plist").Funcs(template.FuncMap{"xml": xmlEscape}).Parse(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>Label</key>
	<string>{{ xml .Label }}</string>
	<key>ProgramArguments</key>
	<array>
		<string>{{ xml .Binary }}</string>
{{- range .Args }}
		<string>{{ xml . }}</string>
{{- end }}
	</array>
	<key>EnvironmentVariables</key>
	<dict>
		<key>PATH</key>
		<string>{{ xml .Path }}</string>
	</dict>
	<key>RunAtLoad</key>
	<true/>
	<key>KeepAlive</key>
	<dict>
		<key>SuccessfulExit</key>
		<false/>
	</dict>
	<key>ProcessType</key>
	<string>Background</string>
	<key>StandardOutPath</key>
	<string>{{ xml .Log }}</string>
	<key>StandardErrorPath</key>
	<string>{{ xml .Log }}</string>
</dict>
</plist>
`))

func xmlEscape(s string) (string, error) {
	var b strings.Builder
	err := xml.EscapeText(&b, []byte(s))
	return b.String(), err
}

// launchdPaths returns the plist and the log file
func launchdPaths() (string, string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", "", err
	}
	return filepath.Join(home, "Library", "LaunchAgents", launchdLabel+".plist"),
		filepath.Join(home, "Library", "Logs", "monobuild", "daemon.log"), nil
}

func launchdService() string {
	return fmt.Sprintf("gui/%d/%s", os.Getuid(), launchdLabel)
}

func renderPlist(o Options, log string) ([]byte, error) {
	var b bytes.Buffer
	err := plistTemplate.Execute(&b, struct {
		Options
		Label, Log string
		Args       []string
	}{o, launchdLabel, log, o.args()})
	return b.Bytes(), err
}

// installLaunchd writes the plist and loads it; a loaded agent is replaced
func installLaunchd(o Options) (string, error) {
	plist, log, err := launchdPaths()
	if err != nil {
		return "", err
	}
	content, err := renderPlist(o, log)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(filepath.Dir(log), 0o755); err != nil {
		return "", err
	}
	if err := writeFile(plist, content); err != nil {
		return "", err
	}

	_, _ = run("launchctl", "bootout", launchdService()) // fails if the agent is not loaded
	domain := fmt.Sprintf("gui/%d", os.Getuid())
	var out []byte
	for range 5 { // bootout finishes in the background; bootstrap fails until it is done
		if out, err = run("launchctl", "bootstrap", domain, plist); err == nil {
			return plist, nil
		}
		time.Sleep(500 * time.Millisecond)
	}
	return "", fmt.Errorf("launchctl bootstrap: %w: %s", err, bytes.TrimSpace(out))
}

func uninstallLaunchd() error {
	plist, _, err := launchdPaths()
	if err != nil {
		return err
	}
	if ok, err := exists(plist); err != nil || !ok {
		return cmpErr(err, ErrNotInstalled)
	}
	_, _ = run("launchctl", "bootout", launchdService()) // fails if the agent is not loaded
	return os.Remove(plist)
}

func statusLaunchd() (string, error) {
	plist, _, err := launchdPaths()
	if err != nil {
		return "", err
	}
	if ok, err := exists(plist); err != nil || !ok {
		return "not installed", err
	}
	out, err := run("launchctl", "print", launchdService())
	if err != nil {
		return "installed, not loaded", nil
	}
	for line := range strings.Lines(string(out)) {
		if state, ok := strings.CutPrefix(strings.TrimSpace(line), "state = "); ok {
			return "installed, " + state, nil
		}
	}
	return "installed, loaded", nil
}

// cmpErr returns err if it is not nil, else fallback
func cmpErr(err, fallback error) error {
	if err != nil {
		return err
	}
	return fallback
}
