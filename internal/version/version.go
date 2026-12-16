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

// Package version holds the version of the build; a release sets the variables with -ldflags -X
package version

import (
	"strconv"
	"strings"
)

var (
	Number = "develop"
	Commit = "dirty"
	Date   = "n/a"
)

// Compatible reports whether two versions have the same major number; a version without a number, such as develop, matches all
func Compatible(a, b string) bool {
	major := func(v string) string {
		m, _, _ := strings.Cut(strings.TrimPrefix(v, "v"), ".")
		return m
	}
	ma, mb := major(a), major(b)
	_, errA := strconv.Atoi(ma)
	_, errB := strconv.Atoi(mb)
	return errA != nil || errB != nil || ma == mb
}
