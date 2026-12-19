//go:build darwin

package service

import (
	"fmt"
	"os"
	"os/exec"
)

const (
	darwinPlistPath = "/Library/LaunchDaemons/com.lanias.daemon.plist"
	darwinLabel     = "com.lanias.daemon"
	darwinLogPath   = "/var/log/lanias.log"
)

func installPlatform(binaryPath string) error {
	// Unload any existing instance cleanly first.
	_ = exec.Command("launchctl", "bootout", "system", darwinPlistPath).Run()
	_ = exec.Command("launchctl", "unload", "-w", darwinPlistPath).Run()

	plist := fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
    <key>Label</key>
    <string>%s</string>
    <key>ProgramArguments</key>
    <array>
        <string>%s</string>
        <string>daemon</string>
    </array>
    <key>RunAtLoad</key>
    <true/>
    <key>KeepAlive</key>
    <true/>
    <key>StandardOutPath</key>
    <string>%s</string>
    <key>StandardErrorPath</key>
    <string>%s</string>
    <key>EnvironmentVariables</key>
    <dict>
        <key>PATH</key>
        <string>/usr/local/bin:/opt/homebrew/bin:/usr/bin:/bin:/usr/sbin:/sbin</string>
    </dict>
</dict>
</plist>
`, darwinLabel, binaryPath, darwinLogPath, darwinLogPath)

	if err := os.WriteFile(darwinPlistPath, []byte(plist), 0o644); err != nil {
		return fmt.Errorf("failed to write %s: %w", darwinPlistPath, err)
	}
	_ = os.Chown(darwinPlistPath, 0, 0)

	// Prefer modern launchctl bootstrap, falling back to legacy launchctl load.
	if out, err := exec.Command("launchctl", "bootstrap", "system", darwinPlistPath).CombinedOutput(); err != nil {
		if out2, err2 := exec.Command("launchctl", "load", "-w", darwinPlistPath).CombinedOutput(); err2 != nil {
			return fmt.Errorf("launchctl failed: %v (%s) / %v (%s)", err, string(out), err2, string(out2))
		}
	}
	return nil
}

func uninstallPlatform() error {
	_ = exec.Command("launchctl", "bootout", "system", darwinPlistPath).Run()
	_ = exec.Command("launchctl", "unload", "-w", darwinPlistPath).Run()
	if err := os.Remove(darwinPlistPath); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("failed to remove %s: %w", darwinPlistPath, err)
	}
	return nil
}
