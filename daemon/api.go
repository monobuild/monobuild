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

package daemon

import "github.com/monobuild/monobuild/api"

// The resources of the API, see package api
type (
	Artifact            = api.Artifact
	ArtifactList        = api.ArtifactList
	Build               = api.Build
	BuildList           = api.BuildList
	BuildRequest        = api.BuildRequest
	Client              = api.Client
	Configuration       = api.Configuration
	ConfigurationStatus = api.ConfigurationStatus
	Event               = api.Event
	FieldError          = api.FieldError
	File                = api.File
	Info                = api.Info
	Problem             = api.Problem
	Stage               = api.Stage
	Status              = api.Status
	Watch               = api.Watch
	WatchList           = api.WatchList
	Workspace           = api.Workspace
)

// The constants of the API, see package api
const (
	ClientVersionHeader        = api.ClientVersionHeader
	ConfigurationFailed        = api.ConfigurationFailed
	ConfigurationNotRun        = api.ConfigurationNotRun
	ConfigurationPending       = api.ConfigurationPending
	ConfigurationRunning       = api.ConfigurationRunning
	ConfigurationSkipped       = api.ConfigurationSkipped
	ConfigurationSucceeded     = api.ConfigurationSucceeded
	ConfigurationUnmet         = api.ConfigurationUnmet
	EventConfigurationFinished = api.EventConfigurationFinished
	EventConfigurationSkipped  = api.EventConfigurationSkipped
	EventConfigurationStarted  = api.EventConfigurationStarted
	EventConfigurationUnmet    = api.EventConfigurationUnmet
	EventFinished              = api.EventFinished
	EventOutput                = api.EventOutput
	EventOutputTruncated       = api.EventOutputTruncated
	EventQueued                = api.EventQueued
	EventStageStarted          = api.EventStageStarted
	EventStarted               = api.EventStarted
	IgnoreFile                 = api.IgnoreFile
	StatusCancelled            = api.StatusCancelled
	StatusFailed               = api.StatusFailed
	StatusQueued               = api.StatusQueued
	StatusRunning              = api.StatusRunning
	StatusSucceeded            = api.StatusSucceeded
	StatusSuperseded           = api.StatusSuperseded
	WorkspaceCommit            = api.WorkspaceCommit
	WorkspaceLocalPath         = api.WorkspaceLocalPath
	WorkspaceUpload            = api.WorkspaceUpload
)
