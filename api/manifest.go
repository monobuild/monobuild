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

package api

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/monobuild/monobuild/internal/ignore"
)

// Manifest lists the files of dir for an upload workspace. In a git repository these are the files that git
// does not ignore; else all files except .git and .jj. Symbolic links are sent when CheckLinks allows them; other
// links and special files are not uploaded: skipped names them, with the reason. Files that a .monobuildignore file (gitignore syntax, in any folder) matches are left out.
// With cacheFile, hashes of files that did not change since the last call are reused.
func Manifest(dir, cacheFile string) (files []File, skipped []string, err error) {
	paths, err := gitFiles(dir)
	if err != nil {
		if paths, err = walkFiles(dir); err != nil {
			return nil, nil, err
		}
	}
	if paths, err = ignore.Filter(dir, paths); err != nil {
		return nil, nil, err
	}
	var cache, next map[string]hashEntry
	if cacheFile != "" {
		cache, next = loadHashCache(cacheFile), map[string]hashEntry{}
		defer func() {
			if err == nil {
				saveHashCache(cacheFile, next) // only the files of this call: deleted files drop out
			}
		}()
	}
	for _, path := range paths {
		info, err := os.Lstat(filepath.Join(dir, filepath.FromSlash(path)))
		switch {
		case errors.Is(err, fs.ErrNotExist): // tracked by git but deleted
			continue
		case err != nil:
			return nil, nil, err
		case info.Mode()&fs.ModeSymlink != 0:
			target, err := os.Readlink(filepath.Join(dir, filepath.FromSlash(path)))
			if err != nil {
				return nil, nil, err
			}
			files = append(files, File{Path: path, Link: filepath.ToSlash(target)})
			continue
		case !info.Mode().IsRegular():
			skipped = append(skipped, path+" (not a regular file)")
			continue
		}
		hash := ""
		if cached, ok := cache[path]; ok && cached == entryOf(info, cached.SHA256) {
			hash = cached.SHA256
		} else if hash, err = hashFile(filepath.Join(dir, filepath.FromSlash(path))); err != nil {
			return nil, nil, err
		}
		if next != nil && time.Since(info.ModTime()) > racyWindow {
			next[path] = entryOf(info, hash)
		}
		files = append(files, File{Path: path, SHA256: hash, Executable: info.Mode().Perm()&0o111 != 0})
	}
	files, refused := CheckLinks(files)
	for _, f := range refused {
		skipped = append(skipped, f.Path+" (a link to "+f.Link+", which is not inside the workspace)")
	}
	return files, skipped, nil
}

// CheckLinks returns the files without the links that could resolve outside the workspace, and those links.
// Each link target must be relative and have .. elements only at its start, not more than the folder of the link
// is deep, and no file or link may be below a link. Then every link stays inside, also through other links;
// a check of the joined path is not enough: with b -> . the target b/../x of a link is the parent folder.
func CheckLinks(files []File) (kept, refused []File) {
	links := make(map[string]bool)
	for _, f := range files {
		if f.Link != "" {
			links[f.Path] = true
		}
	}
	for _, f := range files {
		if (f.Link != "" && !linkInside(f.Path, f.Link)) || belowLink(f.Path, links) {
			refused = append(refused, f)
		} else {
			kept = append(kept, f)
		}
	}
	return kept, refused
}

func linkInside(p, target string) bool {
	if target == "" || strings.HasPrefix(target, "/") || strings.Contains(target, "\\") || filepath.IsAbs(target) {
		return false
	}
	up, leading := 0, true
	for elem := range strings.SplitSeq(target, "/") {
		switch {
		case elem == "..":
			if !leading {
				return false
			}
			up++
		case elem != "" && elem != ".":
			leading = false
		}
	}
	return up <= strings.Count(p, "/") // the depth of the folder of the link
}

func belowLink(p string, links map[string]bool) bool {
	// validate reports bad paths but still calls CheckLinks: an absolute path ends at "/", not "."
	for dir := path.Dir(p); dir != "." && dir != "/"; dir = path.Dir(dir) {
		if links[dir] {
			return true
		}
	}
	return false
}

// gitFiles returns the tracked and the untracked, not ignored files below dir, relative to dir
func gitFiles(dir string) ([]string, error) {
	cmd := exec.Command("git", "ls-files", "--cached", "--others", "--exclude-standard", "-z")
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil {
		return nil, err
	}
	var paths []string
	for path := range bytes.SplitSeq(out, []byte{0}) {
		if len(path) > 0 {
			paths = append(paths, string(path))
		}
	}
	slices.Sort(paths)
	return slices.Compact(paths), nil // a file with a merge conflict is listed one time per stage
}

// IgnoreFile is the name of the files that leave files out of an upload and out of the marker search, in gitignore syntax
const IgnoreFile = ignore.File

func walkFiles(dir string) ([]string, error) {
	var paths []string
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && (d.Name() == ".git" || d.Name() == ".jj") {
			return filepath.SkipDir
		}
		if !d.IsDir() {
			rel, err := filepath.Rel(dir, path)
			if err != nil {
				return err
			}
			paths = append(paths, filepath.ToSlash(rel))
		}
		return nil
	})
	return paths, err
}

func hashFile(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	sum := sha256.New()
	if _, err := io.Copy(sum, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(sum.Sum(nil)), nil
}

// Upload sends the blobs that the daemon misses, from the files of the workspace in dir; it reports their number and size on stderr
func (c *Client) Upload(workspace Workspace, dir string, missing []string, stderr io.Writer) error {
	paths := make(map[string]string, len(workspace.Files))
	for _, f := range workspace.Files {
		paths[f.SHA256] = filepath.Join(dir, filepath.FromSlash(f.Path))
	}
	var size int64
	for _, hash := range missing {
		if info, err := os.Stat(paths[hash]); err == nil {
			size += info.Size()
		}
	}
	fmt.Fprintf(stderr, "monobuild: uploading %d files (%s)\n", len(missing), FormatBytes(size))
	for _, hash := range missing {
		path, ok := paths[hash]
		if !ok {
			return fmt.Errorf("the daemon asked for blob %s, which is not in the workspace", hash)
		}
		if err := c.PutFile(hash, path); err != nil {
			return fmt.Errorf("upload of %s: %w", strings.TrimPrefix(path, dir+string(filepath.Separator)), err)
		}
	}
	return nil
}

func (c *Client) PutFile(hash, path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	resp, err := c.send(context.Background(), http.MethodPut, "/v1/blobs/"+hash, f, http.StatusCreated, http.StatusNoContent)
	if err != nil {
		return err
	}
	return resp.Body.Close()
}

// FormatBytes returns n in KiB, MiB or GiB for messages
func FormatBytes(n int64) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MiB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1f KiB", float64(n)/(1<<10))
	}
	return fmt.Sprintf("%d bytes", n)
}
