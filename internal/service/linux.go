//go:build linux

package service

import (
	"fmt"
	"os"
	"os/exec"
)

const systemdUnitPath = "/etc/systemd/system/lanias.service"

func installPlatform(binaryPath string) error {
	unit := fmt.Sprintf(`[Unit]
Description=lanias - Zero-config automatic .local URLs for LAN web apps
After=network-online.target avahi-daemon.service
Wants=network-online.target avahi-daemon.service

[Service]
Type=simple
ExecStart=%s daemon
Restart=always
RestartSec=2
LimitNOFILE=65535
Environment="PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"

[Install]
WantedBy=multi-user.target
`, binaryPath)

	if err := os.WriteFile(systemdUnitPath, []byte(unit), 0o644); err != nil {
		return fmt.Errorf("failed to write %s: %w", systemdUnitPath, err)
	}

	if out, err := exec.Command("systemctl", "daemon-reload").CombinedOutput(); err != nil {
		return fmt.Errorf("systemctl daemon-reload failed: %v (%s)", err, string(out))
	}
	if out, err := exec.Command("systemctl", "enable", "--now", "lanias.service").CombinedOutput(); err != nil {
		return fmt.Errorf("systemctl enable --now failed: %v (%s)", err, string(out))
	}
	if out, err := exec.Command("systemctl", "restart", "lanias.service").CombinedOutput(); err != nil {
		return fmt.Errorf("systemctl restart failed: %v (%s)", err, string(out))
	}
	return nil
}

func uninstallPlatform() error {
	_ = exec.Command("systemctl", "disable", "--now", "lanias.service").Run()
	if err := os.Remove(systemdUnitPath); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("failed to remove %s: %w", systemdUnitPath, err)
	}
	_ = exec.Command("systemctl", "daemon-reload").Run()
	return nil
}
