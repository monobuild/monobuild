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
	"context"
	"crypto/rand"
	"errors"
	"sync"
	"time"

	"github.com/monobuild/monobuild"
)

// build is the state of one build; the event list is the full history for late subscribers
type build struct {
	ctx    context.Context
	cancel context.CancelFunc

	mu      sync.Mutex
	info    Build
	events  []Event
	changed chan struct{} // changed is closed and replaced when an event is added
}

func newBuild(ctx context.Context, request BuildRequest) *build {
	ctx, cancel := context.WithCancel(ctx)
	return &build{
		ctx:     ctx,
		cancel:  cancel,
		info:    Build{ID: rand.Text(), BuildRequest: request, Status: StatusQueued, CreatedAt: time.Now().UTC()},
		changed: make(chan struct{}),
	}
}

// snapshot returns a copy of the build resource
func (b *build) snapshot() Build {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.info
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
	}
	event.Time = time.Now().UTC()
	b.events = append(b.events, event)
	close(b.changed)
	b.changed = make(chan struct{})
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
func (b *build) finish(err error) {
	status, message := StatusSucceeded, ""
	switch {
	case errors.Is(b.ctx.Err(), context.Canceled):
		status = StatusCancelled
	case err != nil:
		status, message = StatusFailed, err.Error()
	}
	b.add(Event{Type: EventFinished, Status: status, Error: message}, func(info *Build) {
		now := time.Now().UTC()
		info.Status, info.FinishedAt, info.Error = status, &now, message
	})
}

// onEvent converts library events to build events
func (b *build) onEvent(e monobuild.Event) {
	types := map[monobuild.EventType]string{
		monobuild.EventStageStarted:          EventStageStarted,
		monobuild.EventConfigurationStarted:  EventConfigurationStarted,
		monobuild.EventConfigurationFinished: EventConfigurationFinished,
		monobuild.EventConfigurationSkipped:  EventConfigurationSkipped,
	}
	event := Event{Type: types[e.Type], Stage: e.Stage, Configuration: e.Configuration}
	if e.Err != nil {
		event.Error = e.Err.Error()
	}
	b.add(event, nil)
}

// streamWriter turns command output into output events
type streamWriter struct {
	b      *build
	stream string
}

func (w streamWriter) Write(p []byte) (int, error) {
	w.b.add(Event{Type: EventOutput, Stream: w.stream, Data: string(p)}, nil)
	return len(p), nil
}
