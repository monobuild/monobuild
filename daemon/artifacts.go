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
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strconv"

	"github.com/monobuild/monobuild"
	"gocloud.dev/blob"
	_ "gocloud.dev/blob/fileblob" // file:// buckets, the default
	_ "gocloud.dev/blob/gcsblob"  // gs:// buckets
	_ "gocloud.dev/blob/memblob"  // mem:// buckets, for tests
	_ "gocloud.dev/blob/s3blob"   // s3:// buckets
)

// openArtifacts opens the artifact bucket; artifacts need the history, so without it there is none
func (s *Server) openArtifacts(ctx context.Context) error {
	if s.store == nil {
		return nil
	}
	bucket := s.cfg.Artifacts.Bucket
	if bucket == "" {
		dir := filepath.Join(s.cfg.History.Directory, "artifacts")
		bucket = (&url.URL{Scheme: "file", Path: filepath.ToSlash(dir), RawQuery: "create_dir=true&no_tmp_dir=true"}).String()
	}
	b, err := blob.OpenBucket(ctx, bucket)
	if err != nil {
		return fmt.Errorf("artifacts.bucket: %w", err)
	}
	s.artifacts = b
	return nil
}

// artifactKey is the key of an artifact in the bucket: build id, then the path in the workspace
func artifactKey(id, artifactPath string) string {
	return id + "/" + artifactPath
}

// collectArtifacts keeps the files that match the artifact patterns of a configuration that succeeded
func (s *Server) collectArtifacts(ctx context.Context, b *build, workspace string, c *monobuild.BuildConfiguration) {
	note := func(format string, args ...any) {
		b.output(c.Label, "stderr", []byte("monobuild: "+fmt.Sprintf(format, args...)+"\n"))
	}
	if s.artifacts == nil {
		note("artifacts are not kept because the history is off")
		return
	}
	root, err := os.OpenRoot(workspace) // a symlink cannot lead the collection out of the workspace
	if err != nil {
		note("artifacts: %v", err)
		return
	}
	defer root.Close()
	dir, err := filepath.Rel(workspace, c.Directory())
	if err != nil {
		note("artifacts: %v", err)
		return
	}
	for _, pattern := range c.Artifacts {
		full := path.Join(filepath.ToSlash(dir), pattern)
		if !filepath.IsLocal(filepath.FromSlash(full)) {
			note("artifact pattern %q leaves the directory of the configuration", pattern)
			continue
		}
		matches, err := fs.Glob(root.FS(), full)
		if err != nil {
			note("artifact pattern %q: %v", pattern, err)
			continue
		}
		if len(matches) == 0 {
			note("artifact pattern %q matches no file", pattern)
		}
		for _, match := range matches {
			if err := s.keepArtifact(ctx, b, root, match, c.Label); err != nil {
				note("artifact %s: %v", match, err)
			}
		}
	}
}

var errArtifactLimit = errors.New("not kept, the artifacts of this build reached artifacts.maxBytes")

func (s *Server) keepArtifact(ctx context.Context, b *build, root *os.Root, name, configuration string) error {
	info, err := root.Lstat(filepath.FromSlash(name))
	if err != nil || !info.Mode().IsRegular() { // directories and links are not artifacts
		return err
	}
	if !b.reserveArtifact(name, info.Size(), s.cfg.Artifacts.MaxBytes) {
		return errArtifactLimit
	}
	f, err := root.Open(filepath.FromSlash(name))
	if err != nil {
		return err
	}
	defer f.Close()
	w, err := s.artifacts.NewWriter(ctx, artifactKey(b.info.ID, name), &blob.WriterOptions{ContentType: "application/octet-stream"})
	if err != nil {
		return err
	}
	sum := sha256.New()
	size, err := io.Copy(io.MultiWriter(w, sum), io.LimitReader(f, info.Size())) // a file that grows is cut at the reserved size
	if err = errors.Join(err, w.Close()); err != nil {
		return err
	}
	b.addArtifact(Artifact{Path: name, Configuration: configuration, Size: size, SHA256: hex.EncodeToString(sum.Sum(nil))})
	return nil
}

// removeArtifacts deletes the artifacts of builds that the history removed
func (s *Server) removeArtifacts(ids []string) {
	if s.artifacts == nil {
		return
	}
	ctx := context.Background()
	for _, id := range ids {
		iter := s.artifacts.List(&blob.ListOptions{Prefix: id + "/"})
		for {
			obj, err := iter.Next(ctx)
			if errors.Is(err, io.EOF) {
				break
			}
			if err == nil {
				err = s.artifacts.Delete(ctx, obj.Key)
			}
			if err != nil {
				s.log.Error("artifacts of build", "build", id, "err", err)
				break
			}
		}
	}
}

func (s *Server) listArtifacts(w http.ResponseWriter, r *http.Request) {
	if b := s.lookup(w, r); b != nil {
		writeJSON(w, http.StatusOK, "application/json", ArtifactList{Items: append([]Artifact{}, b.snapshot().Artifacts...)})
	}
}

// getArtifact sends one artifact as a download; never inline, so that an HTML artifact cannot run in the web UI
func (s *Server) getArtifact(w http.ResponseWriter, r *http.Request) {
	b := s.lookup(w, r)
	if b == nil {
		return
	}
	name := r.PathValue("path")
	info := b.snapshot()
	known := false
	for _, a := range info.Artifacts {
		known = known || a.Path == name
	}
	if !known || s.artifacts == nil {
		writeProblem(w, r, http.StatusNotFound, "ARTIFACT_NOT_FOUND", "build "+info.ID+" has no artifact "+name, nil)
		return
	}
	reader, err := s.artifacts.NewReader(r.Context(), artifactKey(info.ID, name), nil)
	if err != nil {
		s.log.Error("artifact of build", "artifact", name, "build", info.ID, "err", err)
		writeProblem(w, r, http.StatusInternalServerError, "STORAGE_FAILED", "the daemon could not read the artifact", nil)
		return
	}
	defer reader.Close()
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": path.Base(name)}))
	w.Header().Set("Content-Length", strconv.FormatInt(reader.Size(), 10))
	_, _ = io.Copy(w, reader)
}
