package service

import (
	"fmt"
	"os"
	"path/filepath"
)

// Install installs and starts the system startup daemon (launchd on macOS, systemd on Linux).
func Install(binaryPath string) error {
	if os.Geteuid() != 0 {
		return fmt.Errorf("installing the system daemon requires root privileges; run with sudo")
	}
	if binaryPath == "" {
		exe, err := os.Executable()
		if err != nil {
			return fmt.Errorf("failed to resolve executable path: %w", err)
		}
		binaryPath, err = filepath.EvalSymlinks(exe)
		if err != nil {
			binaryPath = exe
		}
	}
	return installPlatform(binaryPath)
}

// Uninstall stops and removes the system startup daemon.
func Uninstall() error {
	if os.Geteuid() != 0 {
		return fmt.Errorf("uninstalling the system daemon requires root privileges; run with sudo")
	}
	return uninstallPlatform()
}
