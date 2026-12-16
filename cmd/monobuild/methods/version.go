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

package methods

import (
	"fmt"
	"os"
)

var (
	versionNumber = "develop"
	commit        = "dirty"
	date          = "n/a"
)

// PrintHeader prints the name and the version unless quiet is set
func PrintHeader(quiet bool) {
	if !quiet {
		fmt.Fprintln(os.Stdout, "monobuild")
		fmt.Fprintf(os.Stdout, "%s ( %s ) build on %s\n", versionNumber, commit, date)
	}
}
