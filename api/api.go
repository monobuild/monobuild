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

// Package api is the HTTP API of the build daemon: its resources, the client, and the file list of an upload.
package api

import (
	"fmt"
	"time"
)

// The workspace types
const (
	WorkspaceLocalPath = "localPath" // a directory on the machine of the daemon
	WorkspaceUpload    = "upload"    // files that the client uploads; the daemon keeps them per client and path
	WorkspaceCommit    = "commit"    // a clean checkout of a git commit of a directory on the daemon machine; only a watch makes it
)

// Workspace tells the daemon where the sources of a build are
type Workspace struct {
	Type string `json:"type"` // Type is WorkspaceLocalPath, WorkspaceUpload or WorkspaceCommit
	// Path is the absolute base directory for WorkspaceLocalPath and WorkspaceCommit, the directory on the client for WorkspaceUpload
	Path   string `json:"path"`
	Commit string `json:"commit,omitempty"` // Commit is the git commit of a WorkspaceCommit build
	// Files are all files of an upload workspace; the build resource omits them
	Files []File `json:"files,omitempty"`
}

// Artifact is a file that a configuration made and that the daemon kept
type Artifact struct {
	Path          string `json:"path"` // Path is relative to the workspace, with slashes
	Configuration string `json:"configuration"`
	Size          int64  `json:"size"`
	SHA256        string `json:"sha256"`
	Executable    bool   `json:"executable,omitempty"`
}

// ArtifactList is the response of GET /v1/builds/{id}/artifacts
type ArtifactList struct {
	Items []Artifact `json:"items"`
}

// File is one file of an upload workspace
type File struct {
	Path       string `json:"path"`             // Path is relative to the workspace, with slashes
	SHA256     string `json:"sha256,omitempty"` // SHA256 is the hex hash of the content, the id of its blob; empty for a link
	Executable bool   `json:"executable,omitempty"`
	// Link is the target of a symbolic link, relative to the folder of the link, with slashes; see CheckLinks
	Link string `json:"link,omitempty"`
}

// BuildRequest is the body to create a build
type BuildRequest struct {
	Workspace          Workspace `json:"workspace"`
	Limit              string    `json:"limit,omitempty"`              // Limit builds only this build configuration and its dependencies
	DisableParallelism bool      `json:"disableParallelism,omitempty"` // DisableParallelism runs all configurations one after the other
	MarkerName         string    `json:"markerName,omitempty"`         // MarkerName is the name of the marker files; default .MONOBUILD
	SkipUnmet          bool      `json:"skipUnmet,omitempty"`          // SkipUnmet skips configurations whose required labels the daemon lacks; default: the build is refused
	// SkipDependencies runs only the Limit configuration, without its dependencies; a coordinator sends one configuration this way
	SkipDependencies bool `json:"skipDependencies,omitempty"`
	// Secrets are variables that the daemon adds after its own secrets and masks in the output; the build resource never has them
	Secrets map[string]string `json:"secrets,omitempty"`
}

// ClientVersionHeader carries the version of the client; the daemon accepts a build only from a client with the same major version
const ClientVersionHeader = "Monobuild-Client-Version"

// Watch is the watch resource: the daemon builds each new HEAD commit of the git repository at Workspace.Path
// in a clean checkout. A watch lives in memory only; a restart of the daemon ends it.
type Watch struct {
	ID string `json:"id"`
	BuildRequest
	Commit    string    `json:"commit"` // Commit is the HEAD that the watch saw last
	CreatedAt time.Time `json:"createdAt"`
	LastBuild string    `json:"lastBuild,omitempty"` // LastBuild is the id of the build of the last new commit
	Error     string    `json:"error,omitempty"`     // Error is why the last new commit got no build
}

// WatchList is the collection of watches
type WatchList struct {
	Items []Watch `json:"items"`
}

// Status is the state of a build
type Status string

// The states of a build
const (
	StatusQueued    Status = "queued"
	StatusRunning   Status = "running"
	StatusSucceeded Status = "succeeded"
	StatusFailed    Status = "failed"
	StatusCancelled Status = "cancelled"
	// StatusSuperseded is a queued build that a newer build of the same workspace with the same options replaced
	StatusSuperseded Status = "superseded"
)

// Build is the build resource
type Build struct {
	ID string `json:"id"`
	BuildRequest
	Client     string     `json:"client,omitempty"` // Client is the token name of a remote client; empty for the socket
	Status     Status     `json:"status"`
	CreatedAt  time.Time  `json:"createdAt"`
	StartedAt  *time.Time `json:"startedAt,omitempty"`
	FinishedAt *time.Time `json:"finishedAt,omitempty"`
	Error      string     `json:"error,omitempty"` // Error is the reason of a failed build
	// SupersededBy is the id of the build that replaced this queued build
	SupersededBy string  `json:"supersededBy,omitempty"`
	Stages       []Stage `json:"stages"` // Stages is the graph of the build in execution order
	// Artifacts are the files that the daemon kept from configurations that succeeded
	Artifacts []Artifact `json:"artifacts,omitempty"`
}

// Stage is a step of the build graph; its configurations depend only on earlier stages
type Stage struct {
	Label          string          `json:"label"`
	Configurations []Configuration `json:"configurations"`
}

// ConfigurationStatus is the state of a build configuration
type ConfigurationStatus string

// The states of a build configuration
const (
	ConfigurationPending   ConfigurationStatus = "pending"
	ConfigurationRunning   ConfigurationStatus = "running"
	ConfigurationSucceeded ConfigurationStatus = "succeeded"
	ConfigurationFailed    ConfigurationStatus = "failed"
	ConfigurationSkipped   ConfigurationStatus = "skipped" // excluded by the limit
	ConfigurationUnmet     ConfigurationStatus = "unmet"   // the daemon lacks a required label (skipUnmet); error is the reason
	ConfigurationNotRun    ConfigurationStatus = "notRun"  // the build ended before the configuration started
)

// Configuration is a node of the build graph
type Configuration struct {
	Label           string              `json:"label"`
	Dependencies    []string            `json:"dependencies,omitempty"`
	Parallel        bool                `json:"parallel,omitempty"`
	Status          ConfigurationStatus `json:"status"`
	StartedAt       *time.Time          `json:"startedAt,omitempty"`
	FinishedAt      *time.Time          `json:"finishedAt,omitempty"`
	Error           string              `json:"error,omitempty"`
	OutputTruncated bool                `json:"outputTruncated,omitempty"` // OutputTruncated is set when the output reached the limit
	Worker          string              `json:"worker,omitempty"`          // Worker is the address of the worker that runs the configuration, on a coordinator
}

// BuildList is a page of the build collection, newest first
type BuildList struct {
	Items      []Build `json:"items"`
	NextBefore string  `json:"nextBefore,omitempty"` // NextBefore is the before value for the next page; omitted on the last page
}

// The types of build events
const (
	EventQueued                = "queued" // the build waits; WaitingFor is the build that uses the workspace, empty if it waits for a free slot
	EventStarted               = "started"
	EventStageStarted          = "stageStarted"
	EventConfigurationStarted  = "configurationStarted"
	EventConfigurationFinished = "configurationFinished"
	EventConfigurationSkipped  = "configurationSkipped"
	EventConfigurationUnmet    = "configurationUnmet" // error is the reason
	EventOutput                = "output"             // Stream is stdout or stderr, Data the text, Configuration the source
	EventOutputTruncated       = "outputTruncated"    // the configuration reached the output limit; later output is dropped
	EventFinished              = "finished"
)

// Event is one line of the event stream of a build
type Event struct {
	Time          time.Time `json:"time"`
	Type          string    `json:"type"`
	WaitingFor    string    `json:"waitingFor,omitempty"`
	Stage         string    `json:"stage,omitempty"`
	Configuration string    `json:"configuration,omitempty"`
	Stream        string    `json:"stream,omitempty"`
	Data          string    `json:"data,omitempty"`
	Status        Status    `json:"status,omitempty"`
	Error         string    `json:"error,omitempty"`
	SupersededBy  string    `json:"supersededBy,omitempty"` // SupersededBy is set on the finished event of a superseded build
}

// Info is the daemon resource
type Info struct {
	Version string `json:"version"`
	WebURL  string `json:"webURL,omitempty"` // WebURL is the address of the web UI; omitted if it is off
	// RemoteURL is the address for clients on other machines; omitted if it is off
	RemoteURL string `json:"remoteURL,omitempty"`
	// TailscaleURL is the web UI on the tailnet; omitted if it is off
	TailscaleURL string `json:"tailscaleURL,omitempty"`
	// Labels are the labels of the daemon host; a configuration runs only if the host has all labels in its requires field
	Labels    []string `json:"labels"`
	MaxBuilds int      `json:"maxBuilds"` // MaxBuilds is the number of builds that run at the same time
	Running   int      `json:"running"`   // Running is the number of builds that run now
	Queued    int      `json:"queued"`    // Queued is the number of builds that wait for their workspace or a slot
	// Coordinator is set if the daemon sends the configurations to workers; then it reports no labels
	Coordinator bool `json:"coordinator,omitempty"`
}

// Problem is an RFC 9457 error response
type Problem struct {
	Type       string                `json:"type"`
	Title      string                `json:"title"`
	Status     int                   `json:"status"`
	Detail     string                `json:"detail,omitempty"`
	Instance   string                `json:"instance,omitempty"`
	Code       string                `json:"code"`
	Validation map[string]FieldError `json:"validation,omitempty"`
	Missing    []string              `json:"missing,omitempty"` // Missing are the blob hashes that a client must upload (code BLOBS_MISSING)
}

// FieldError describes one invalid field of a request
type FieldError struct {
	Value any    `json:"value"`
	Error string `json:"error"`
}

// Error lets clients return a Problem as an error
func (p *Problem) Error() string {
	return fmt.Sprintf("%s (%s): %s", p.Title, p.Code, p.Detail)
}
