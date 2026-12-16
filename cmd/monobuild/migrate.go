package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/monobuild/monobuild/cmd/internal/methods"
	"github.com/monobuild/monobuild/daemon"
)

// MigrateDaemonConfig converts the YAML daemon configuration (configPath or the default daemon.yaml) into a .json file next to it
func MigrateDaemonConfig(configPath string) error {
	fmt.Fprintln(os.Stderr, methods.Deprecation)
	if configPath == "" {
		p, err := daemon.DefaultConfigPath()
		if err != nil {
			return err
		}
		configPath = strings.TrimSuffix(p, ".json") + ".yaml"
	}
	ext := filepath.Ext(configPath)
	if ext != ".yaml" && ext != ".yml" {
		return fmt.Errorf("%s: give the YAML file with -daemon-config", configPath)
	}
	content, err := os.ReadFile(configPath)
	if err != nil {
		return err
	}
	converted, err := methods.YAMLToJSON(content, &daemon.Config{}, daemon.ConfigOptions)
	if err != nil {
		return fmt.Errorf("%s: %w", configPath, err)
	}
	target := strings.TrimSuffix(configPath, ext) + ".json"
	file, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600) // never overwrite a JSON configuration
	if err != nil {
		return err
	}
	_, err = file.Write(converted)
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	fmt.Printf("converted %s to %s; check it, then delete %s and restart the daemon (with `monobuild install` if the service names the old file)\n", configPath, target, configPath)
	return nil
}
