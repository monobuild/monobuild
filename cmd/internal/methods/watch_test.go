package methods

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func gitIn(t *testing.T, dir string, args ...string) {
	t.Helper()
	args = append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@example.com"}, args...)
	if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v: %s", args, err, out)
	}
}

func commitFile(t *testing.T, dir, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, "v.txt"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	gitIn(t, dir, "add", ".")
	gitIn(t, dir, "commit", "--quiet", "-m", content)
}

func TestWatchHere(t *testing.T) {
	dir := t.TempDir()
	gitIn(t, dir, "init", "--quiet")
	commitFile(t, dir, "one")

	ctx, cancel := context.WithCancel(t.Context())
	seen := make(chan string, 4)
	done := make(chan error, 1)
	go func() {
		done <- watchHere(ctx, dir, 10*time.Millisecond, func(_ context.Context, work string) error {
			content, err := os.ReadFile(filepath.Join(work, "v.txt"))
			seen <- string(content)
			return errors.Join(err, errors.New("a failed build does not end the watch"))
		})
	}()
	time.Sleep(300 * time.Millisecond) // the watch starts at "one"
	for _, want := range []string{"two", "three"} {
		commitFile(t, dir, want)
		select {
		case got := <-seen:
			if got != want {
				t.Errorf("built %q, want %q", got, want)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("no build of %s", want)
		}
	}
	cancel()
	if err := <-done; err != nil {
		t.Errorf("end: %v", err)
	}
}
