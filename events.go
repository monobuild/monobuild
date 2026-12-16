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

// EventType is the kind of a progress event
type EventType int

const (
	EventStageStarted          EventType = iota // a stage starts
	EventConfigurationStarted                   // a build configuration starts
	EventConfigurationFinished                  // a build configuration is done; Err is set if it failed
	EventConfigurationSkipped                   // a build configuration is skipped because of the limit
	EventConfigurationUnmet                     // a build configuration is skipped because the host lacks a required label; Err is the reason
)

// Event reports the progress of a build
type Event struct {
	Type          EventType
	Stage         string // Stage is the label of the stage
	Configuration string // Configuration is the label of the build configuration; empty for stage events
	Err           error  // Err is the result of a finished build configuration, or the reason of an unmet one
}

// emit sends an event to OnEvent if it is set
func (c *MonoBuild) emit(event Event) {
	if c.OnEvent != nil {
		c.OnEvent(event)
	}
}
