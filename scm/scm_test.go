package scm

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// repo makes a git repository with a commit of file sub/a.txt and returns its folder
func repo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	run(t, dir, "init", "--quiet")
	commit(t, dir, "one")
	return dir
}

// commit writes content to sub/a.txt and commits it
func commit(t *testing.T, dir, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(dir, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "sub", "a.txt"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	run(t, dir, "add", ".")
	run(t, dir, "-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "--quiet", "-m", content)
}

func run(t *testing.T, dir string, args ...string) {
	t.Helper()
	if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v: %s", args, err, out)
	}
}

func TestWatchAndCheckout(t *testing.T) {
	dir := repo(t)
	first, err := Head(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	commits := make(chan string, 4)
	head, err := Watch(t.Context(), filepath.Join(dir, "sub"), 10*time.Millisecond, func(c string) { commits <- c }, func(err error) { t.Error(err) })
	if err != nil || head != first {
		t.Fatalf("start: %s, %v; want %s", head, err, first)
	}
	commit(t, dir, "two")
	if err := os.WriteFile(filepath.Join(dir, "sub", "a.txt"), []byte("not committed"), 0o644); err != nil {
		t.Fatal(err)
	}
	var second string
	select {
	case second = <-commits:
	case <-time.After(5 * time.Second):
		t.Fatal("no commit seen")
	}
	if second == first {
		t.Fatal("the same commit again")
	}

	for want, c := range map[string]string{"one": first, "two": second} {
		work, remove, err := Checkout(t.Context(), filepath.Join(dir, "sub"), c)
		if err != nil {
			t.Fatal(err)
		}
		got, err := os.ReadFile(filepath.Join(work, "a.txt"))
		remove()
		if err != nil || string(got) != want {
			t.Errorf("checkout of %s: %q, %v; want %q", want, got, err, want)
		}
		if _, err := os.Stat(work); !os.IsNotExist(err) {
			t.Errorf("checkout of %s not removed: %v", want, err)
		}
	}
}

func TestWatchWithoutCommit(t *testing.T) {
	dir := t.TempDir()
	run(t, dir, "init", "--quiet")
	if _, err := Watch(t.Context(), dir, time.Second, func(string) {}, func(error) {}); err == nil {
		t.Error("a repository without a commit: no error")
	}
	if _, err := Watch(t.Context(), t.TempDir(), time.Second, func(string) {}, func(error) {}); err == nil {
		t.Error("not a repository: no error")
	}
}

func TestCheckoutMissingFolder(t *testing.T) {
	dir := repo(t)
	first, _ := Head(t.Context(), dir)
	newDir := filepath.Join(dir, "new")
	if err := os.Mkdir(newDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, _, err := Checkout(t.Context(), newDir, first); err == nil {
		t.Error("a folder that the commit does not have: no error")
	}
}
