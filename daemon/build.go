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

import (
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"log/slog"
	"maps"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/monobuild/monobuild"
)

// build is the state of one build; the event list is the full history for late subscribers
type build struct {
	ctx       context.Context
	cancel    context.CancelFunc
	maxOutput int64  // maxOutput is the output limit per configuration in bytes
	store     *store // store keeps the build on disk; nil without history

	mu            sync.Mutex
	info          Build
	events        []Event
	changed       chan struct{}        // changed is closed and replaced when an event is added
	outputBytes   map[string]int64     // outputBytes counts the output per configuration; above maxOutput means truncated
	eventLog      *os.File             // eventLog receives the events; nil without history
	storeFailed   bool                 // storeFailed is set after the first store error, which is logged
	supersededBy  string               // supersededBy is the id of the newer build that replaced this queued build
	masker        *strings.Replacer    // masker hides secret values in the output; nil without secrets
	pending       map[[2]string][]byte // pending are unfinished lines per configuration and stream, kept back for masking
	artifactBytes int64                // artifactBytes are the reserved bytes of artifacts
	artifactNames map[string]bool      // artifactNames are the kept artifacts, so that two patterns keep a file one time
	files         []File               // files are the files of an upload workspace; the build resource omits them
	secrets       map[string]string    // secrets are the secrets of the request; the build resource omits them
	dir           string               // dir is the base directory of the build graph; for an upload the directory of the markers only
	cleanup       func()               // cleanup runs after the build; nil if there is nothing to remove
	seq           uint64               // seq is the creation order; set by Server.start before the build runs
}

func newBuild(ctx context.Context, request BuildRequest, client string, stages []Stage, maxOutput int64, st *store) *build {
	ctx, cancel := context.WithCancel(ctx)
	b := &build{
		ctx:         ctx,
		cancel:      cancel,
		maxOutput:   maxOutput,
		store:       st,
		info:        Build{ID: rand.Text(), BuildRequest: request, Client: client, Status: StatusQueued, CreatedAt: time.Now().UTC(), Stages: stages},
		changed:     make(chan struct{}),
		outputBytes: make(map[string]int64),
	}
	if st != nil {
		var err error
		b.eventLog, err = st.eventLog(b.info.ID)
		b.storeError(err)
		b.storeError(st.save(b.info))
	}
	return b
}

// storedBuild returns a finished build that was read from the store
func storedBuild(info Build, events []Event) *build {
	return &build{ctx: context.Background(), cancel: func() {}, info: info, events: events, changed: make(chan struct{})}
}

// storeError logs the first error of the store; the build goes on without a complete history
func (b *build) storeError(err error) {
	if err != nil && !b.storeFailed {
		b.storeFailed = true
		slog.Error("history of build", "package", "daemon", "build", b.info.ID, "err", err)
	}
}

// closeLog closes the event file after the last event
func (b *build) closeLog() {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.eventLog != nil {
		b.storeError(b.eventLog.Close())
		b.eventLog = nil
	}
}

// stagesOf converts the stages of the library to the build graph
func stagesOf(stages []*monobuild.Stage) []Stage {
	result := make([]Stage, 0, len(stages))
	for _, s := range stages {
		stage := Stage{Label: s.Label, Configurations: make([]Configuration, 0, len(s.Configurations))}
		for _, c := range s.Configurations {
			status := ConfigurationPending
			switch {
			case c.Skipped():
				status = ConfigurationSkipped
			case c.Unmet() != "":
				status = ConfigurationUnmet
			}
			stage.Configurations = append(stage.Configurations, Configuration{Label: c.Label, Dependencies: c.Dependencies, Parallel: c.Parallel, Status: status, Error: c.Unmet()})
		}
		result = append(result, stage)
	}
	return result
}

// configurationOf returns the node of info with the label, or nil
func configurationOf(info *Build, label string) *Configuration {
	for i := range info.Stages {
		for j := range info.Stages[i].Configurations {
			if info.Stages[i].Configurations[j].Label == label {
				return &info.Stages[i].Configurations[j]
			}
		}
	}
	return nil
}

// snapshot returns a copy of the build resource; the graph is copied because updates change it
func (b *build) snapshot() Build {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.snapshotLocked()
}

// snapshotLocked is snapshot with b.mu held
func (b *build) snapshotLocked() Build {
	info := b.info
	info.Stages = slices.Clone(info.Stages)
	for i := range info.Stages {
		info.Stages[i].Configurations = slices.Clone(info.Stages[i].Configurations)
	}
	return info
}

// done reports whether the build is finished
func (b *build) done() bool {
	switch b.snapshot().Status {
	case StatusQueued, StatusRunning:
		return false
	}
	return true
}

// add appends an event; update changes the build resource in the same step
func (b *build) add(event Event, update func(*Build)) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if update != nil {
		update(&b.info)
		b.saveLocked()
	}
	b.appendLocked(event)
}

// saveLocked writes the build resource to the store; b.mu must be held
func (b *build) saveLocked() {
	if b.store != nil {
		b.storeError(b.store.save(b.snapshotLocked()))
	}
}

// appendLocked appends an event and wakes the subscribers; b.mu must be held
func (b *build) appendLocked(event Event) {
	event.Time = time.Now().UTC()
	b.events = append(b.events, event)
	if b.eventLog != nil {
		line, err := json.Marshal(event)
		if err == nil {
			_, err = b.eventLog.Write(append(line, '\n'))
		}
		b.storeError(err)
	}
	close(b.changed)
	b.changed = make(chan struct{})
}

// output adds command output of a configuration up to the output limit
// reserveArtifact counts size against the limit of the build; false if the artifact does not fit or is kept already
func (b *build) reserveArtifact(name string, size, limit int64) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.artifactBytes+size > limit || b.artifactNames[name] {
		return false
	}
	if b.artifactNames == nil {
		b.artifactNames = make(map[string]bool)
	}
	b.artifactBytes += size
	b.artifactNames[name] = true
	return true
}

func (b *build) addArtifact(a Artifact) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.info.Artifacts = append(b.info.Artifacts, a)
	b.saveLocked()
}

// setWorker records the worker of a configuration
func (b *build) setWorker(configuration, address string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if c := configurationOf(&b.info, configuration); c != nil {
		c.Worker = address
		b.saveLocked()
	}
}

// setSecrets hides the values in all later output
func (b *build) setSecrets(values []string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.masker = newMasker(values)
	b.pending = make(map[[2]string][]byte)
}

// output adds output of a configuration; with secrets it masks complete lines and keeps an unfinished line back,
// because a value can be split across two writes
func (b *build) output(configuration, stream string, p []byte) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.masker == nil {
		b.emitLocked(configuration, stream, p)
		return
	}
	key := [2]string{configuration, stream}
	data := append(b.pending[key], p...)
	end := bytes.LastIndexByte(data, '\n') + 1
	if len(data)-end > maxPendingLine { // shortcut: a value across this cut is not masked; such long lines are rare
		end = len(data)
	}
	b.pending[key] = slices.Clone(data[end:])
	if end > 0 {
		b.emitLocked(configuration, stream, []byte(b.masker.Replace(string(data[:end]))))
	}
}

// flushOutput emits the unfinished lines of a configuration, or of all configurations if it is empty
func (b *build) flushOutput(configuration string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	byName := func(x, y [2]string) int { return cmp.Or(strings.Compare(x[0], y[0]), strings.Compare(x[1], y[1])) }
	for _, key := range slices.SortedFunc(maps.Keys(b.pending), byName) {
		if data := b.pending[key]; len(data) > 0 && (configuration == "" || key[0] == configuration) {
			b.emitLocked(key[0], key[1], []byte(b.masker.Replace(string(data))))
			delete(b.pending, key)
		}
	}
}

func (b *build) emitLocked(configuration, stream string, p []byte) {
	used := b.outputBytes[configuration]
	if used > b.maxOutput {
		return
	}
	remaining := b.maxOutput - used
	if int64(len(p)) <= remaining {
		b.outputBytes[configuration] = used + int64(len(p))
		b.appendLocked(Event{Type: EventOutput, Configuration: configuration, Stream: stream, Data: string(p)})
		return
	}
	if remaining > 0 {
		b.appendLocked(Event{Type: EventOutput, Configuration: configuration, Stream: stream, Data: string(p[:remaining])})
	}
	b.outputBytes[configuration] = b.maxOutput + 1
	b.appendLocked(Event{Type: EventOutputTruncated, Configuration: configuration})
	if c := configurationOf(&b.info, configuration); c != nil {
		c.OutputTruncated = true
		b.saveLocked()
	}
}

// since returns the events from index i, whether the build is finished, and a channel that is closed on the next event
func (b *build) since(i int) ([]Event, bool, <-chan struct{}) {
	b.mu.Lock()
	defer b.mu.Unlock()
	finished := b.info.Status != StatusQueued && b.info.Status != StatusRunning
	return b.events[i:], finished, b.changed
}

func (b *build) start() {
	b.add(Event{Type: EventStarted}, func(info *Build) {
		now := time.Now().UTC()
		info.Status, info.StartedAt = StatusRunning, &now
	})
}

// finish sets the result; a cancelled context means the build was cancelled
// queueKey identifies the workspace for the queue: an upload belongs to its client and client path
func (b *build) queueKey() string {
	switch b.info.Workspace.Type {
	case WorkspaceUpload:
		return "upload\x00" + b.info.Client + "\x00" + b.info.Workspace.Path
	case WorkspaceCommit: // a checkout shares no files with the directory, so it does not wait for its builds
		return "commit\x00" + b.info.Workspace.Path
	}
	return b.info.Workspace.Path
}

// supersede ends a queued build that the build with id replaces
func (b *build) supersede(id string) {
	b.mu.Lock()
	b.supersededBy = id
	b.mu.Unlock()
	b.cancel()
}

func (b *build) finish(err error) {
	b.flushOutput("")
	b.mu.Lock()
	by := b.supersededBy
	b.mu.Unlock()
	status, message := StatusSucceeded, ""
	switch {
	case by != "":
		status = StatusSuperseded
	case errors.Is(b.ctx.Err(), context.Canceled):
		status = StatusCancelled
	case err != nil:
		status, message = StatusFailed, err.Error()
	}
	b.add(Event{Type: EventFinished, Status: status, Error: message, SupersededBy: by}, func(info *Build) {
		now := time.Now().UTC()
		info.Status, info.FinishedAt, info.Error, info.SupersededBy = status, &now, message, by
		for i := range info.Stages {
			for j := range info.Stages[i].Configurations {
				if c := &info.Stages[i].Configurations[j]; c.Status == ConfigurationPending {
					c.Status = ConfigurationNotRun
				}
			}
		}
	})
}

// onEvent converts library events to build events
func (b *build) onEvent(e monobuild.Event) {
	if e.Type == monobuild.EventConfigurationFinished {
		b.flushOutput(e.Configuration) // the commands are done; their last line has no newline
	}
	types := map[monobuild.EventType]string{
		monobuild.EventStageStarted:          EventStageStarted,
		monobuild.EventConfigurationStarted:  EventConfigurationStarted,
		monobuild.EventConfigurationFinished: EventConfigurationFinished,
		monobuild.EventConfigurationSkipped:  EventConfigurationSkipped,
		monobuild.EventConfigurationUnmet:    EventConfigurationUnmet,
	}
	event := Event{Type: types[e.Type], Stage: e.Stage, Configuration: e.Configuration}
	if e.Err != nil {
		event.Error = e.Err.Error()
	}
	b.add(event, func(info *Build) {
		c := configurationOf(info, e.Configuration)
		if c == nil {
			return
		}
		now := time.Now().UTC()
		switch e.Type {
		case monobuild.EventConfigurationStarted:
			c.Status, c.StartedAt = ConfigurationRunning, &now
		case monobuild.EventConfigurationFinished:
			c.Status, c.FinishedAt, c.Error = ConfigurationSucceeded, &now, event.Error
			if e.Err != nil {
				c.Status = ConfigurationFailed
			}
		case monobuild.EventConfigurationSkipped:
			c.Status = ConfigurationSkipped
		case monobuild.EventConfigurationUnmet:
			c.Status, c.Error = ConfigurationUnmet, event.Error
		}
	})
}

// streamWriter turns the command output of a configuration into output events
type streamWriter struct {
	b             *build
	configuration string
	stream        string
}

func (w streamWriter) Write(p []byte) (int, error) {
	w.b.output(w.configuration, w.stream, p)
	return len(p), nil
}
