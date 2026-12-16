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
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"time"
)

const (
	buildFile  = "build.json"
	eventsFile = "events.ndjson"
)

// validID matches the ids from crypto/rand.Text; it keeps request paths out of other directories
var validID = regexp.MustCompile(`^[A-Z2-7]{26}$`)

// store keeps finished and running builds on disk: one directory per build with build.json and events.ndjson
type store struct {
	dir  string
	days int
}

func newStore(dir string, days int) (*store, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	return &store{dir: dir, days: days}, nil
}

// save writes the build resource atomically
func (st *store) save(info Build) error {
	dir := filepath.Join(st.dir, info.ID)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	content, err := json.Marshal(info)
	if err != nil {
		return err
	}
	tmp := filepath.Join(dir, buildFile+".tmp")
	if err := os.WriteFile(tmp, content, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(dir, buildFile))
}

// eventLog opens the event file of a build for appending
func (st *store) eventLog(id string) (*os.File, error) {
	if err := os.MkdirAll(filepath.Join(st.dir, id), 0o700); err != nil {
		return nil, err
	}
	return os.OpenFile(filepath.Join(st.dir, id, eventsFile), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
}

// loadInfo reads the build resource; fs.ErrNotExist means there is no such build
func (st *store) loadInfo(id string) (Build, error) {
	var info Build
	if !validID.MatchString(id) {
		return info, fs.ErrNotExist
	}
	content, err := os.ReadFile(filepath.Join(st.dir, id, buildFile))
	if err != nil {
		return info, err
	}
	return info, json.Unmarshal(content, &info)
}

// load reads the build resource and its events
func (st *store) load(id string) (Build, []Event, error) {
	info, err := st.loadInfo(id)
	if err != nil {
		return info, nil, err
	}
	file, err := os.Open(filepath.Join(st.dir, id, eventsFile))
	if errors.Is(err, fs.ErrNotExist) {
		return info, nil, nil
	}
	if err != nil {
		return info, nil, err
	}
	defer file.Close()
	var events []Event
	decoder := json.NewDecoder(bufio.NewReader(file))
	for decoder.More() {
		var e Event
		if err := decoder.Decode(&e); err != nil {
			break // the last line is incomplete after a crash
		}
		events = append(events, e)
	}
	return info, events, nil
}

// list returns all stored builds without their events
func (st *store) list() ([]Build, error) {
	entries, err := os.ReadDir(st.dir)
	if err != nil {
		return nil, err
	}
	builds := make([]Build, 0, len(entries))
	for _, entry := range entries {
		if info, err := st.loadInfo(entry.Name()); err == nil {
			builds = append(builds, info)
		}
	}
	return builds, nil
}

// prune deletes builds that were created more than days ago and returns their ids
func (st *store) prune(now time.Time) ([]string, error) {
	builds, err := st.list()
	if err != nil {
		return nil, err
	}
	limit := now.AddDate(0, 0, -st.days)
	var errs []error
	var removed []string
	for _, info := range builds {
		if info.CreatedAt.Before(limit) {
			errs = append(errs, os.RemoveAll(filepath.Join(st.dir, info.ID)))
			removed = append(removed, info.ID)
		}
	}
	return removed, errors.Join(errs...)
}

// recover marks builds that were not finished when the daemon stopped as failed
func (st *store) recover(now time.Time) error {
	builds, err := st.list()
	if err != nil {
		return err
	}
	var errs []error
	for _, info := range builds {
		if info.Status != StatusQueued && info.Status != StatusRunning {
			continue
		}
		info.Status, info.FinishedAt, info.Error = StatusFailed, &now, "the daemon stopped"
		for i := range info.Stages {
			for j := range info.Stages[i].Configurations {
				switch c := &info.Stages[i].Configurations[j]; c.Status {
				case ConfigurationPending:
					c.Status = ConfigurationNotRun
				case ConfigurationRunning:
					c.Status, c.FinishedAt, c.Error = ConfigurationFailed, &now, "the daemon stopped"
				}
			}
		}
		if err := st.save(info); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", info.ID, err))
		}
	}
	return errors.Join(errs...)
}
