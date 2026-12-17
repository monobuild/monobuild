package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/monobuild/monobuild/api"
)

// GetArtifacts downloads all artifacts of a build into dir; it keeps their paths and overwrites a file only with force.
// With several daemons in the client configuration, it asks one after the other for the build.
func GetArtifacts(o Options, id, dir string, force bool) error {
	ctx := context.Background()
	client, artifacts, err := findArtifacts(ctx, o, id)
	if err != nil {
		return err
	}
	if len(artifacts) == 0 {
		fmt.Printf("build %s has no artifacts\n", id)
		return nil
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	root, err := os.OpenRoot(dir) // the paths come from the daemon: they must stay inside dir
	if err != nil {
		return err
	}
	defer root.Close()
	flags := os.O_WRONLY | os.O_CREATE | os.O_EXCL
	if force {
		flags = os.O_WRONLY | os.O_CREATE | os.O_TRUNC
	}
	for _, a := range artifacts {
		name := filepath.FromSlash(a.Path)
		if !filepath.IsLocal(name) {
			return fmt.Errorf("artifact %q: the path leaves the output directory", a.Path)
		}
		if err := root.MkdirAll(filepath.Dir(name), 0o755); err != nil {
			return err
		}
		f, err := root.OpenFile(name, flags, 0o644)
		if errors.Is(err, os.ErrExist) {
			return fmt.Errorf("%s exists; use --force to overwrite", filepath.Join(dir, name))
		}
		if err != nil {
			return err
		}
		sum := sha256.New()
		err = errors.Join(client.DownloadArtifact(ctx, id, a.Path, io.MultiWriter(f, sum)), f.Close())
		if err == nil && hex.EncodeToString(sum.Sum(nil)) != a.SHA256 {
			err = errors.New("the content does not match the hash")
		}
		if err != nil {
			_ = root.Remove(name)
			return fmt.Errorf("artifact %s: %w", a.Path, err)
		}
		fmt.Println(filepath.Join(dir, name))
	}
	return nil
}

// findArtifacts returns the artifacts of the build and the client of the first daemon that has the build; it goes on
// after a daemon that does not answer or does not know the build, and stops at another refusal, for example of the token
func findArtifacts(ctx context.Context, o Options, id string) (*api.Client, []api.Artifact, error) {
	list, err := endpoints(o)
	if err != nil {
		return nil, nil, err
	}
	var errs []error
	for _, e := range list {
		client, address, err := e.Connect(o.DaemonToken)
		if err != nil {
			return nil, nil, err
		}
		artifacts, err := client.Artifacts(ctx, id)
		problem, isProblem := errors.AsType[*api.Problem](err)
		if err == nil || isProblem && problem.Code != "BUILD_NOT_FOUND" {
			return client, artifacts, err
		}
		errs = append(errs, fmt.Errorf("daemon at %s: %w", address, err))
	}
	if len(errs) == 1 {
		return nil, nil, errors.Unwrap(errs[0])
	}
	return nil, nil, fmt.Errorf("no daemon has build %s: %w", id, errors.Join(errs...))
}
