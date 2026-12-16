package main

import (
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/monobuild/monobuild"
	"github.com/monobuild/monobuild/cmd/internal/methods"
)

// Migrate converts the YAML markers below the current directory to JSON, in place
func Migrate(markerName string) error {
	fmt.Fprintln(os.Stderr, methods.Deprecation)
	dir, err := os.Getwd()
	if err != nil {
		return err
	}
	return filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || !d.IsDir() {
			return err
		}
		marker := filepath.Join(path, markerName)
		content, err := os.ReadFile(marker)
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if jsontext.Value(content).IsValid() {
			return nil // already converted
		}
		converted, err := methods.YAMLToJSON(content, &monobuild.BuildConfiguration{}, nil)
		if err != nil {
			return fmt.Errorf("%s: %w", marker, err)
		}
		if err := replaceFile(marker, converted); err != nil {
			return err
		}
		fmt.Println("converted", marker)
		return nil
	})
}

// replaceFile writes content to path through a temporary file and a rename and keeps the mode of path
func replaceFile(path string, content []byte) error {
	stat, err := os.Stat(path)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".monobuild-migrate-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name()) // fails after the rename, which is fine
	if _, err := tmp.Write(content); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmp.Name(), stat.Mode().Perm()); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
