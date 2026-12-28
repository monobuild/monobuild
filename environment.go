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
	"slices"

	"mvdan.cc/sh/v3/expand"
)

// environment layers marker variables over base and iteration-specific overrides over both.
func (configuration *BuildConfiguration) environment(base []string, overrides ...string) expand.Environ {
	env := slices.Clip(base) // append must not write into a slice that parallel configurations share
	for k, v := range configuration.Environment {
		env = append(env, k+"="+v)
	}
	return expand.ListEnviron(append(env, overrides...)...)
}
