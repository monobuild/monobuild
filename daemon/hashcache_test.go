package daemon

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func manifestHashes(t *testing.T, dir, cacheFile string) map[string]string {
	t.Helper()
	files, _, err := Manifest(dir, cacheFile)
	if err != nil {
		t.Fatal(err)
	}
	hashes := map[string]string{}
	for _, f := range files {
		hashes[f.Path] = f.SHA256
	}
	return hashes
}

func TestHashCache(t *testing.T) {
	dir, cacheFile := t.TempDir(), filepath.Join(t.TempDir(), "sub", "cache.json")
	writeFiles(t, dir, map[string]string{"old.txt": "aaaa", "new.txt": "bbbb", "gone.txt": "cccc"})
	old := time.Now().Add(-time.Hour)
	for _, name := range []string{"old.txt", "gone.txt"} {
		if err := os.Chtimes(filepath.Join(dir, name), old, old); err != nil {
			t.Fatal(err)
		}
	}
	manifestHashes(t, dir, cacheFile)
	cache := loadHashCache(cacheFile)
	if _, ok := cache["new.txt"]; ok || cache["old.txt"].SHA256 != hashOf("aaaa") {
		t.Fatalf("a file changed in the last %v must not be cached, an older one must: %v", racyWindow, cache)
	}
	if info, err := os.Stat(cacheFile); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("cache file: %v, %v", info, err)
	}

	// same size and mtime: the cached hash is used, without reading the file
	writeFiles(t, dir, map[string]string{"old.txt": "zzzz"})
	if err := os.Chtimes(filepath.Join(dir, "old.txt"), old, old); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dir, "gone.txt")); err != nil {
		t.Fatal(err)
	}
	if got := manifestHashes(t, dir, cacheFile)["old.txt"]; got != hashOf("aaaa") {
		t.Fatalf("the cached hash was not used: %s", got)
	}
	if _, ok := loadHashCache(cacheFile)["gone.txt"]; ok {
		t.Fatal("a deleted file stays in the cache")
	}

	// another mtime: the file is hashed again
	newer := old.Add(time.Minute)
	if err := os.Chtimes(filepath.Join(dir, "old.txt"), newer, newer); err != nil {
		t.Fatal(err)
	}
	if got := manifestHashes(t, dir, cacheFile)["old.txt"]; got != hashOf("zzzz") {
		t.Fatalf("a changed file was not hashed again: %s", got)
	}
}

func TestHashCacheBroken(t *testing.T) {
	dir, cacheFile := t.TempDir(), filepath.Join(t.TempDir(), "cache.json")
	writeFiles(t, dir, map[string]string{"a.txt": "aaaa"})
	if err := os.WriteFile(cacheFile, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := manifestHashes(t, dir, cacheFile)["a.txt"]; got != hashOf("aaaa") {
		t.Fatalf("hash %s with a broken cache", got)
	}
}

func TestDefaultHashCache(t *testing.T) {
	a, err := DefaultHashCache("/x/a")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := DefaultHashCache("/x/b")
	if a == b || filepath.Base(filepath.Dir(a)) != "hashes" {
		t.Fatalf("%s, %s", a, b)
	}
}
