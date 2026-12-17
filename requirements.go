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
	"fmt"
	"runtime"
	"slices"
	"strings"
)

// HostLabels returns the labels of every host, os:<GOOS> and arch:<GOARCH>, followed by extra
func HostLabels(extra ...string) []string {
	return append([]string{"os:" + runtime.GOOS, "arch:" + runtime.GOARCH}, extra...)
}

// UnmetError lists the build configurations that cannot run on this host
type UnmetError struct {
	Labels  []string // Labels are the labels of the host; nil for the hosts of MonoBuild.Hosts
	Reasons []string // Reasons has one entry per configuration, "label: reason", in stage order
}

func (e *UnmetError) Error() string {
	if e.Labels == nil { // the hosts of MonoBuild.Hosts
		return "build configurations cannot run on any host: " + strings.Join(e.Reasons, "; ")
	}
	return fmt.Sprintf("build configurations cannot run on this host (labels %s): %s", strings.Join(e.Labels, ", "), strings.Join(e.Reasons, "; "))
}

// checkRequirements marks each configuration that requires a label the host does not have, and each configuration
// that depends on such a configuration; without SkipUnmet it returns an *UnmetError if it marked one
func (c *MonoBuild) checkRequirements() error {
	var reasons []string
	for _, stage := range c.stages { // in stage order a dependency is checked before its dependents
		for _, cfg := range stage.Configurations {
			cfg.unmet = ""
			if cfg.skip {
				continue
			}
			if reason := c.missing(cfg.Requires); reason != "" {
				cfg.unmet = reason
			} else if i := slices.IndexFunc(cfg.Dependencies, func(d string) bool { return c.configurations[d].unmet != "" }); i >= 0 {
				cfg.unmet = "depends on " + cfg.Dependencies[i]
			}
			if cfg.unmet != "" {
				reasons = append(reasons, cfg.Label+": "+cfg.unmet)
			}
		}
	}
	if len(reasons) > 0 && !c.SkipUnmet {
		labels := c.Labels
		if c.Hosts != nil {
			labels = nil
		}
		return &UnmetError{Labels: labels, Reasons: reasons}
	}
	return nil
}

// missing returns why no host can run a configuration with the required labels; empty if a host can
func (c *MonoBuild) missing(requires []string) string {
	if c.Hosts == nil {
		missing := slices.DeleteFunc(slices.Clone(requires), func(label string) bool { return slices.Contains(c.Labels, label) })
		if len(missing) == 0 {
			return ""
		}
		return "missing labels " + strings.Join(missing, ", ")
	}
	for _, host := range c.Hosts {
		if !slices.ContainsFunc(requires, func(label string) bool { return !slices.Contains(host, label) }) {
			return ""
		}
	}
	return "no host has all of the labels " + strings.Join(requires, ", ")
}
