package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/monobuild/monobuild/api"
	"github.com/monobuild/monobuild/daemon"
	"github.com/monobuild/monobuild/service"
)

// InstallService installs and starts the daemon service; empty binary means this binary
func InstallService(binary, configPath string) error {
	if binary == "" {
		var err error
		if binary, err = os.Executable(); err != nil {
			return err
		}
	}
	binary, err := filepath.Abs(binary)
	if err != nil {
		return err
	}
	if configPath != "" {
		if configPath, err = filepath.Abs(configPath); err != nil {
			return err
		}
	}
	file, err := service.Install(service.Options{Binary: binary, ConfigPath: configPath, Path: os.Getenv("PATH")})
	if err != nil {
		return err
	}
	fmt.Printf("installed %s\n", file)
	return nil
}

// UninstallService stops and removes the daemon service
func UninstallService() error {
	if err := service.Uninstall(); err != nil {
		return err
	}
	fmt.Println("uninstalled")
	return nil
}

// ServiceStatus prints whether the daemon service is installed and running, and what the daemon reports
func ServiceStatus(configPath string) error {
	status, err := service.Status()
	fmt.Println("service:", cmp.Or(status, "unknown"))
	cfg, cfgErr := daemon.LoadConfig(configPath)
	if cfgErr != nil {
		return errors.Join(err, cfgErr)
	}
	info, infoErr := api.NewClient(cfg.Socket).Info(context.Background())
	if infoErr != nil {
		fmt.Println("daemon: not reachable at", cfg.Socket)
		return err
	}
	fmt.Printf("daemon: version %s, web UI %s, remote clients %s, tailnet web UI %s\n",
		info.Version, cmp.Or(info.WebURL, "off"), cmp.Or(info.RemoteURL, "off"), cmp.Or(info.TailscaleURL, "off"))
	if info.Coordinator {
		fmt.Printf("coordinator: the workers run the builds (%d in the configuration)\n", len(cfg.Workers))
	} else {
		fmt.Println("labels:", strings.Join(info.Labels, ", "))
	}
	return err
}
