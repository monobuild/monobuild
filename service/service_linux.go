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

// Install writes the service file and starts the daemon; it returns the path of the service file
func Install(o Options) (string, error) { return installSystemd(o) }

// Uninstall stops the daemon and removes the service file
func Uninstall() error { return uninstallSystemd() }

// Status describes whether the service is installed and running
func Status() (string, error) { return statusSystemd() }
