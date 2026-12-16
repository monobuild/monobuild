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
	"io/fs"
	"os"
	"path/filepath"
	"time"
)

// racyWindow: a file changed less than this before it was hashed can change again with the same mtime, so its
// hash is not cached (the "racy git" problem)
const racyWindow = 2 * time.Second

// hashEntry is the cached hash of a file and the file state it belongs to
type hashEntry struct {
	Size    int64  `json:"size"`
	ModTime int64  `json:"modTime"` // ModTime in nanoseconds
	Mode    uint32 `json:"mode"`
	Inode   uint64 `json:"inode"` // Inode is 0 where the system has none
	SHA256  string `json:"sha256"`
}

func entryOf(info fs.FileInfo, hash string) hashEntry {
	return hashEntry{Size: info.Size(), ModTime: info.ModTime().UnixNano(), Mode: uint32(info.Mode()), Inode: inode(info), SHA256: hash}
}

// DefaultHashCache returns the hash cache file for the workspace dir, in the user cache directory
func DefaultHashCache(dir string) (string, error) {
	cache, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256([]byte(abs))
	return filepath.Join(cache, "monobuild", "hashes", hex.EncodeToString(sum[:16])+".json"), nil
}

// loadHashCache reads a hash cache; a missing or broken file is an empty cache
func loadHashCache(path string) map[string]hashEntry {
	entries := map[string]hashEntry{}
	if content, err := os.ReadFile(path); err == nil {
		if json.Unmarshal(content, &entries) != nil {
			return map[string]hashEntry{}
		}
	}
	return entries
}

// saveHashCache writes a hash cache; it is only a cache, so errors are ignored
func saveHashCache(path string, entries map[string]hashEntry) {
	content, err := json.Marshal(entries)
	if err != nil || os.MkdirAll(filepath.Dir(path), 0o700) != nil {
		return
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), "hashes")
	if err != nil {
		return
	}
	_, err = tmp.Write(content)
	if err = errors.Join(err, tmp.Close()); err == nil {
		err = os.Rename(tmp.Name(), path) // CreateTemp makes the file with mode 0600
	}
	if err != nil {
		_ = os.Remove(tmp.Name())
	}
}
