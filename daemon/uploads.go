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
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// blobGrace keeps a blob that no workspace uses yet, so that a queued build still finds it
const blobGrace = 24 * time.Hour

var errHashMismatch = errors.New("the content does not match the hash")

// uploads keeps the blobs (content by SHA-256) and the workspaces of uploaded builds
type uploads struct {
	dir      string
	days     int          // days removes a workspace that no build used for this many days
	maxBytes int64        // maxBytes limits the size of all blobs together
	size     atomic.Int64 // size is the size of all blobs, including the ones that are written now
	mu       sync.Mutex   // mu orders prune against the start of a sync
}

// errUploadsFull means that a blob would take the blobs over maxBytes
var errUploadsFull = errors.New("the uploads directory is full")

// reserved is a writer that counts what it writes against the size of the uploads, and refuses what does not fit
type reserved struct {
	u       *uploads
	written int64
}

func (r *reserved) Write(p []byte) (int, error) {
	if r.u.size.Add(int64(len(p))) > r.u.maxBytes {
		r.u.size.Add(-int64(len(p)))
		return 0, errUploadsFull
	}
	r.written += int64(len(p))
	return len(p), nil
}

// workspaceState is the last sync of a workspace, next to its directory
type workspaceState struct {
	Used  time.Time             `json:"used"`
	Files map[string]syncedFile `json:"files"`
}

// syncedFile is a file as sync wrote it; a changed size or time means a build changed it
type syncedFile struct {
	Link    string    `json:"link,omitempty"`
	SHA256  string    `json:"sha256"`
	Size    int64     `json:"size"`
	ModTime time.Time `json:"modTime"`
}

func newUploads(dir string, days int, maxBytes int64) (*uploads, error) {
	if dir == "" { // a relative empty path would put the uploads into the working directory
		return nil, errors.New("the uploads directory is not set")
	}
	for _, sub := range []string{"blobs", "workspaces", "tmp"} {
		if err := os.MkdirAll(filepath.Join(dir, sub), 0o700); err != nil {
			return nil, err
		}
	}
	u := &uploads{dir: dir, days: days, maxBytes: maxBytes}
	var size int64
	err := filepath.WalkDir(filepath.Join(dir, "blobs"), func(_ string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		info, err := d.Info()
		if err == nil {
			size += info.Size()
		}
		return err
	})
	u.size.Store(size)
	return u, err
}

func (u *uploads) blobPath(hash string) string {
	return filepath.Join(u.dir, "blobs", hash[:2], hash)
}

// put stores a blob after it checks the hash; created is false if the blob was there
func (u *uploads) put(hash string, r io.Reader) (created bool, err error) {
	path := u.blobPath(hash)
	if _, err := os.Stat(path); err == nil {
		return false, nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return false, err
	}
	tmp, err := os.CreateTemp(filepath.Join(u.dir, "tmp"), "blob")
	if err != nil {
		return false, err
	}
	defer os.Remove(tmp.Name()) // fails after the rename, which is fine
	sum := sha256.New()
	count := &reserved{u: u}
	defer func() {
		if !created {
			u.size.Add(-count.written)
		}
	}()
	_, err = io.Copy(io.MultiWriter(count, tmp, sum), r) // count first: refuse before the disk gets the bytes
	if err = errors.Join(err, tmp.Close()); err != nil {
		return false, err
	}
	if hex.EncodeToString(sum.Sum(nil)) != hash {
		return false, errHashMismatch
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return false, err
	}
	return true, nil
}

// missing returns the hashes without a blob; it touches the others so that prune keeps them until the build syncs
func (u *uploads) missing(files []File) []string {
	now := time.Now()
	seen := make(map[string]bool, len(files))
	var missing []string
	for _, f := range files {
		if f.Link != "" || seen[f.SHA256] { // a link has no content
			continue
		}
		seen[f.SHA256] = true
		if err := os.Chtimes(u.blobPath(f.SHA256), now, now); err != nil {
			missing = append(missing, f.SHA256)
		}
	}
	return missing
}

// workspaceDir returns the directory of a workspace key; the hash keeps client names and paths out of file names
func (u *uploads) workspaceDir(key string) string {
	sum := sha256.Sum256([]byte(key))
	return filepath.Join(u.dir, "workspaces", hex.EncodeToString(sum[:16]))
}

// sync makes the files of a workspace equal to the upload; files that builds made and that were never uploaded stay
func (u *uploads) sync(key string, files []File) (string, error) {
	dir := u.workspaceDir(key)
	statePath := dir + ".json"
	u.mu.Lock()
	state, err := readState(statePath)
	if err == nil {
		state.Used = time.Now().UTC()
		err = writeState(statePath, state) // before the files, so that prune does not remove the workspace now
	}
	u.mu.Unlock()
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	root, err := os.OpenRoot(dir) // a symlink that a build made cannot lead a write out of the workspace
	if err != nil {
		return "", err
	}
	defer root.Close()

	next := make(map[string]syncedFile, len(files))
	for _, f := range files {
		next[f.Path] = syncedFile{}
	}
	for path := range state.Files { // first, so that a removed file can become a directory
		if _, ok := next[path]; !ok {
			if err := root.Remove(filepath.FromSlash(path)); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return "", fmt.Errorf("%s: %w", path, err)
			}
		}
	}
	for _, f := range files {
		name, mode := filepath.FromSlash(f.Path), fs.FileMode(0o644)
		if f.Link != "" {
			if err := writeLink(root, name, f.Link); err != nil {
				return "", fmt.Errorf("%s: %w", f.Path, err)
			}
			next[f.Path] = syncedFile{Link: f.Link}
			continue
		}
		if f.Executable {
			mode = 0o755
		}
		if old, ok := state.Files[f.Path]; ok && old.SHA256 == f.SHA256 {
			if info, err := root.Lstat(name); err == nil && info.Mode().IsRegular() && info.Mode().Perm() == mode &&
				info.Size() == old.Size && info.ModTime().Equal(old.ModTime) {
				next[f.Path] = old
				continue
			}
		}
		synced, err := u.writeFile(root, name, f.SHA256, mode)
		if err != nil {
			return "", fmt.Errorf("%s: %w", f.Path, err)
		}
		next[f.Path] = synced
	}
	state.Files = next
	return dir, writeState(statePath, state)
}

// writeLink makes name a symbolic link to target; through root, so a link that a build made cannot redirect it
func writeLink(root *os.Root, name, target string) error {
	if current, err := root.Readlink(name); err == nil && current == filepath.FromSlash(target) {
		return nil
	}
	if dir := filepath.Dir(name); dir != "." {
		if err := root.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	if err := root.RemoveAll(name); err != nil {
		return err
	}
	return root.Symlink(filepath.FromSlash(target), name)
}

func (u *uploads) writeFile(root *os.Root, name, hash string, mode fs.FileMode) (syncedFile, error) {
	if dir := filepath.Dir(name); dir != "." {
		if err := root.MkdirAll(dir, 0o755); err != nil {
			return syncedFile{}, err
		}
	}
	if info, err := root.Lstat(name); err == nil && !info.Mode().IsRegular() {
		if err := root.RemoveAll(name); err != nil {
			return syncedFile{}, err
		}
	}
	src, err := os.Open(u.blobPath(hash))
	if err != nil {
		return syncedFile{}, err
	}
	defer src.Close()
	dst, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, mode)
	if err != nil {
		return syncedFile{}, err
	}
	_, err = io.Copy(dst, src)
	if err = errors.Join(err, dst.Close(), root.Chmod(name, mode)); err != nil {
		return syncedFile{}, err
	}
	info, err := root.Lstat(name)
	if err != nil {
		return syncedFile{}, err
	}
	return syncedFile{SHA256: hash, Size: info.Size(), ModTime: info.ModTime()}, nil
}

// prune removes workspaces that no build used for days, blobs that no workspace uses and old temporary files
func (u *uploads) prune(now time.Time) error {
	u.mu.Lock()
	defer u.mu.Unlock()
	var errs []error
	used := make(map[string]bool)
	workspaces := filepath.Join(u.dir, "workspaces")
	entries, err := os.ReadDir(workspaces)
	if err != nil {
		return err
	}
	for _, e := range entries {
		statePath := filepath.Join(workspaces, e.Name())
		if !strings.HasSuffix(statePath, ".json") {
			continue
		}
		state, err := readState(statePath)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if now.Sub(state.Used) > time.Duration(u.days)*24*time.Hour {
			errs = append(errs, os.RemoveAll(strings.TrimSuffix(statePath, ".json")), os.Remove(statePath))
			continue
		}
		for _, f := range state.Files {
			used[f.SHA256] = true
		}
	}
	for _, sub := range []string{"blobs", "tmp"} {
		errs = append(errs, filepath.WalkDir(filepath.Join(u.dir, sub), func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || used[d.Name()] {
				return err
			}
			if info, err := d.Info(); err == nil && now.Sub(info.ModTime()) > blobGrace {
				if err := os.Remove(path); err != nil {
					return err
				}
				if sub == "blobs" { // files in tmp are counted only while put writes them
					u.size.Add(-info.Size())
				}
			}
			return nil
		}))
	}
	return errors.Join(errs...)
}

// readState returns an empty state if the workspace was never synced
func readState(path string) (workspaceState, error) {
	state := workspaceState{Files: map[string]syncedFile{}}
	content, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return state, nil
	}
	if err != nil {
		return state, err
	}
	err = json.Unmarshal(content, &state)
	return state, err
}

func writeState(path string, state workspaceState) error {
	content, err := json.Marshal(state)
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, content, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
