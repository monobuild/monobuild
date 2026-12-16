package methods

import (
	"cmp"
	"fmt"
	"os"
	"path/filepath"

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

// ServiceStatus prints whether the daemon service is installed and running
func ServiceStatus() error {
	status, err := service.Status()
	fmt.Println(cmp.Or(status, "unknown"))
	return err
}
