package main

import (
	"bytes"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/monobuild/monobuild/api"
	"github.com/monobuild/monobuild/internal/files"
)

// clientConfig is the client configuration: the daemons that mb-cli can send builds to
type clientConfig struct {
	Daemons []api.Endpoint `json:"daemons"`
}

// defaultClientConfig returns <user config dir>/monobuild/client.json
func defaultClientConfig() (string, error) {
	dir, err := os.UserConfigDir()
	return filepath.Join(dir, "monobuild", "client.json"), err
}

// loadClientConfig reads the client configuration; an empty path means defaultClientConfig, which is optional
func loadClientConfig(path string) (clientConfig, error) {
	var cfg clientConfig
	explicit := path != ""
	if !explicit {
		p, err := defaultClientConfig()
		if err != nil {
			return cfg, err
		}
		path = p
	}
	content, err := os.ReadFile(path)
	switch {
	case !explicit && errors.Is(err, fs.ErrNotExist):
		return cfg, nil
	case err != nil:
		return cfg, err
	case len(bytes.TrimSpace(content)) == 0:
		return cfg, nil
	}
	if err := json.Unmarshal(content, &cfg, json.RejectUnknownMembers(true)); err != nil {
		return cfg, fmt.Errorf("%s: %w", path, err)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return cfg, err
	}
	for i, d := range cfg.Daemons {
		if d.Remote() && d.TokenFile == "" {
			return cfg, fmt.Errorf("%s: daemons[%d]: a remote daemon needs tokenFile", path, i)
		}
		cfg.Daemons[i] = api.Endpoint{Address: files.ExpandHome(d.Address, home), CA: files.ExpandHome(d.CA, home), TokenFile: files.ExpandHome(d.TokenFile, home)}
	}
	return cfg, nil
}

// endpoints returns the daemons for o: the daemon of --daemon-address, else those of the client configuration,
// else the default socket
func endpoints(o Options) ([]api.Endpoint, error) {
	if o.DaemonAddress != "" {
		return []api.Endpoint{{Address: o.DaemonAddress, CA: o.DaemonCA}}, nil
	}
	cfg, err := loadClientConfig(o.ClientConfig)
	if err != nil || len(cfg.Daemons) > 0 {
		return cfg.Daemons, err
	}
	return []api.Endpoint{{}}, nil
}
