package methods

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/monobuild/monobuild/daemon"
	"github.com/monobuild/monobuild/scm"
)

// WatchSCM builds each new HEAD commit of the git repository in the current directory, in a clean checkout.
// With the local daemon, the daemon watches and the command returns; else it watches here until SIGINT or SIGTERM.
func WatchSCM(o Options, interval time.Duration) error {
	PrintHeader(o.Quiet)
	dir, err := os.Getwd()
	if err != nil {
		return err
	}
	ctx, stop := interruptible()
	defer stop()
	if !o.Daemon {
		return watchHere(ctx, dir, interval, func(ctx context.Context, work string) error {
			// a checkout is a new folder each time, a copy of a repository that the user builds anyway
			return withTrustedMise(work, func() error { return buildLocal(ctx, work, o) })
		})
	}
	d, err := connect(o)
	if err != nil {
		return err
	}
	if d.remote() {
		// shortcut: no hash cache, because each checkout has new modification times; every build hashes all files
		return watchHere(ctx, dir, interval, func(ctx context.Context, work string) error { return d.build(ctx, work, dir, "", o) })
	}
	watch, err := d.client.CreateWatch(context.Background(), buildRequest(daemon.Workspace{Type: daemon.WorkspaceLocalPath, Path: dir}, o))
	if err != nil {
		return fmt.Errorf("daemon at %s: %w", d.address, err)
	}
	fmt.Printf("the daemon builds each new commit of %s (now at %s); `mb-cli watch scm stop` ends it, and so does a restart of the daemon\n",
		watch.Workspace.Path, short(watch.Commit))
	if d.info.WebURL != "" {
		fmt.Printf("builds: %s\n", d.info.WebURL)
	}
	return nil
}

// WatchSCMStop ends the watch of the local daemon for the current directory
func WatchSCMStop(o Options) error {
	dir, err := os.Getwd()
	if err != nil {
		return err
	}
	if dir, err = filepath.EvalSymlinks(dir); err != nil { // the daemon keeps the path without links
		return err
	}
	d, err := connect(o)
	if err != nil {
		return err
	}
	if d.remote() {
		return errors.New("only the local daemon has watches; a watch with a remote daemon runs in the foreground and Ctrl+C ends it")
	}
	watches, err := d.client.Watches(context.Background())
	if err != nil {
		return fmt.Errorf("daemon at %s: %w", d.address, err)
	}
	for _, w := range watches {
		if w.Workspace.Path == dir {
			if err := d.client.DeleteWatch(context.Background(), w.ID); err != nil {
				return fmt.Errorf("daemon at %s: %w", d.address, err)
			}
			fmt.Printf("the daemon no longer watches %s\n", dir)
			return nil
		}
	}
	return fmt.Errorf("the daemon does not watch %s", dir)
}

// watchHere builds each new commit of dir with build until ctx ends; a failed build does not end the watch.
// While a build runs, only the newest of the new commits waits.
func watchHere(ctx context.Context, dir string, interval time.Duration, build func(ctx context.Context, work string) error) error {
	commits := make(chan string, 1)
	head, err := scm.Watch(ctx, dir, interval, func(commit string) {
		select { // only this goroutine sends, so after the drain the send does not block
		case <-commits:
		default:
		}
		commits <- commit
	}, func(err error) { fmt.Fprintf(os.Stderr, "monobuild: %v\n", err) })
	if err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "monobuild: watching %s (now at %s); Ctrl+C ends it\n", dir, short(head))
	for {
		select {
		case <-ctx.Done():
			return nil
		case commit := <-commits:
			fmt.Fprintf(os.Stderr, "monobuild: building commit %s\n", short(commit))
			err := buildCheckout(ctx, dir, commit, build)
			switch {
			case ctx.Err() != nil:
				return nil
			case err != nil:
				fmt.Fprintf(os.Stderr, "monobuild: commit %s failed: %v\n", short(commit), err)
			default:
				fmt.Fprintf(os.Stderr, "monobuild: commit %s succeeded\n", short(commit))
			}
		}
	}
}

// buildCheckout runs build in a clean checkout of commit and removes the checkout after it
func buildCheckout(ctx context.Context, dir, commit string, build func(ctx context.Context, work string) error) error {
	work, remove, err := scm.Checkout(ctx, dir, commit)
	if err != nil {
		return err
	}
	defer remove()
	return build(ctx, work)
}

// withTrustedMise runs f with the mise configurations in dir trusted; the builds of a watch run one after the other
func withTrustedMise(dir string, f func() error) error {
	const name = "MISE_TRUSTED_CONFIG_PATHS"
	old, had := os.LookupEnv(name)
	value := dir
	if had && old != "" {
		value = old + string(os.PathListSeparator) + dir
	}
	if err := os.Setenv(name, value); err != nil {
		return err
	}
	defer func() {
		if had {
			_ = os.Setenv(name, old)
		} else {
			_ = os.Unsetenv(name)
		}
	}()
	return f()
}

// short returns the abbreviated commit hash
func short(commit string) string {
	return commit[:min(len(commit), 12)]
}
