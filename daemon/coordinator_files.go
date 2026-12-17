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
	"fmt"
	"io"
	"maps"
	"path/filepath"
	"slices"
	"strings"

	"github.com/monobuild/monobuild"
	"github.com/monobuild/monobuild/api"
)

// request returns the job for c on the worker at address: the workspace with the artifacts of the dependencies of
// c that ran on other workers, and the paths of the files on this machine by hash (empty for an artifact)
func (d *dispatch) request(c *monobuild.BuildConfiguration, address string, stderr io.Writer) (BuildRequest, map[string]string, error) {
	d.source.Do(func() {
		d.files, d.paths, d.skipped, d.sourceErr = d.s.workspaceFiles(d.b)
		for _, p := range d.skipped {
			fmt.Fprintf(stderr, "monobuild: not sent to the workers: %s\n", p)
		}
	})
	if d.sourceErr != nil {
		return BuildRequest{}, nil, d.sourceErr
	}
	files := make(map[string]File, len(d.files))
	paths := make(map[string]string, len(d.paths))
	for _, f := range d.files {
		files[f.Path] = f
	}
	for hash, path := range d.paths {
		paths[hash] = path
	}
	dependencies := d.dependencies(c)
	d.mu.Lock()
	for _, a := range d.b.snapshot().Artifacts {
		if dependencies[a.Configuration] && d.placements[a.Configuration] != address { // on the same worker the files are there
			files[a.Path] = File{Path: a.Path, SHA256: a.SHA256, Executable: a.Executable}
			if _, ok := paths[a.SHA256]; !ok {
				paths[a.SHA256] = ""
			}
		}
	}
	d.mu.Unlock()
	path := d.b.info.Workspace.Path
	if d.b.info.Client != "" { // two clients can have the same path
		path = d.b.info.Client + ":" + path
	}
	return BuildRequest{
		Workspace:        Workspace{Type: WorkspaceUpload, Path: path, Files: slices.SortedFunc(maps.Values(files), func(a, b File) int { return strings.Compare(a.Path, b.Path) })},
		Limit:            c.Label,
		SkipDependencies: true,
		MarkerName:       d.b.info.MarkerName,
		Secrets:          d.secrets,
	}, paths, nil
}

// blobPath returns a file on this machine with the content of hash; an artifact is first copied into the uploads
func (d *dispatch) blobPath(ctx context.Context, hash string, paths map[string]string) (string, error) {
	path, ok := paths[hash]
	if !ok {
		return "", fmt.Errorf("the worker asked for blob %s, which is not in the job", hash)
	}
	if path != "" {
		return path, nil
	}
	for _, a := range d.b.snapshot().Artifacts {
		if a.SHA256 != hash {
			continue
		}
		reader, err := d.s.artifacts.NewReader(ctx, artifactKey(d.b.info.ID, a.Path), nil)
		if err != nil {
			return "", err
		}
		defer reader.Close()
		if _, err := d.s.uploads.put(hash, reader); err != nil {
			return "", err
		}
		return d.s.uploads.blobPath(hash), nil
	}
	return "", fmt.Errorf("artifact %s is gone", hash)
}

// dependencies returns the labels of the direct and indirect dependencies of c
func (d *dispatch) dependencies(c *monobuild.BuildConfiguration) map[string]bool {
	byLabel := make(map[string]*monobuild.BuildConfiguration)
	for _, stage := range d.mb.Stages() {
		for _, configuration := range stage.Configurations {
			byLabel[configuration.Label] = configuration
		}
	}
	result := make(map[string]bool)
	pending := slices.Clone(c.Dependencies)
	for len(pending) > 0 {
		label := pending[0]
		pending = pending[1:]
		if !result[label] && byLabel[label] != nil {
			result[label] = true
			pending = append(pending, byLabel[label].Dependencies...)
		}
	}
	return result
}

// keepArtifacts copies the artifacts of the job into the artifacts of the build
func (d *dispatch) keepArtifacts(ctx context.Context, w available, id, configuration string, stderr io.Writer) {
	artifacts, err := w.client.Artifacts(ctx, id)
	if err != nil {
		fmt.Fprintf(stderr, "monobuild: artifacts of worker %s: %v\n", w.address, err)
		return
	}
	for _, a := range artifacts {
		if err := d.s.copyArtifact(ctx, d.b, w.client, id, a, configuration); err != nil {
			fmt.Fprintf(stderr, "monobuild: artifact %s: %v\n", a.Path, err)
		}
	}
}

// workspaceFiles returns the files of the workspace of b for the workers, the files on this machine by hash, and the
// files that are not sent, with the reason
func (s *Server) workspaceFiles(b *build) ([]File, map[string]string, []string, error) {
	paths := make(map[string]string)
	if b.info.Workspace.Type == WorkspaceUpload {
		for _, f := range b.files {
			if f.Link == "" {
				paths[f.SHA256] = s.uploads.blobPath(f.SHA256)
			}
		}
		return b.files, paths, nil, nil
	}
	cacheFile := ""
	if b.info.Workspace.Type == WorkspaceLocalPath { // a checkout of a commit has new modification times each time
		cacheFile, _ = api.DefaultHashCache(b.dir) // without a cache every file is hashed
	}
	files, skipped, err := api.Manifest(b.dir, cacheFile)
	for _, f := range files {
		if f.Link == "" {
			paths[f.SHA256] = filepath.Join(b.dir, filepath.FromSlash(f.Path))
		}
	}
	return files, paths, skipped, err
}
