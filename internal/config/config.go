package config

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
)

const (
	DefaultConfigPath   = "/etc/lanias/config.json"
	DefaultProxyPort    = 80
	DefaultPeerPort     = 7319
	DefaultPollInterval = 2500 // milliseconds
	DefaultProbeTimeout = 450  // milliseconds
)

// Config holds optional overrides loaded from /etc/lanias/config.json.
type Config struct {
	HostTag         string            `json:"host_tag,omitempty"`
	ProxyPort       int               `json:"proxy_port,omitempty"`
	PeerPort        int               `json:"peer_port,omitempty"`
	PollIntervalMs  int               `json:"poll_interval_ms,omitempty"`
	ProbeTimeoutMs  int               `json:"probe_timeout_ms,omitempty"`
	IgnorePorts     []int             `json:"ignore_ports,omitempty"`
	IgnoreProcesses []string          `json:"ignore_processes,omitempty"`
	PortAliases     map[int]string    `json:"port_aliases,omitempty"`
	Interface       string            `json:"interface,omitempty"`
	StaticPeers     []string          `json:"static_peers,omitempty"`
	// IncludeAllHTTP, when true, exposes raw JSON/API/404 HTTP listeners too.
	// Defaults to false so only browser-accessible HTML web interfaces are shown.
	IncludeAllHTTP  bool              `json:"include_all_http,omitempty"`
}

// Default returns a Config populated with sensible defaults.
func Default() Config {
	return Config{
		ProxyPort:      DefaultProxyPort,
		PeerPort:       DefaultPeerPort,
		PollIntervalMs: DefaultPollInterval,
		ProbeTimeoutMs: DefaultProbeTimeout,
	}
}

// Load reads config from path (or DefaultConfigPath if empty).
// Missing files are not an error and return defaults.
func Load(path string) (Config, error) {
	cfg := Default()
	if path == "" {
		path = DefaultConfigPath
	}

	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return cfg, nil
		}
		return cfg, err
	}

	if err := json.Unmarshal(data, &cfg); err != nil {
		return cfg, err
	}
	if cfg.ProxyPort <= 0 {
		cfg.ProxyPort = DefaultProxyPort
	}
	if cfg.PeerPort <= 0 {
		cfg.PeerPort = DefaultPeerPort
	}
	if cfg.PollIntervalMs < 500 {
		cfg.PollIntervalMs = DefaultPollInterval
	}
	if cfg.ProbeTimeoutMs <= 0 {
		cfg.ProbeTimeoutMs = DefaultProbeTimeout
	}
	cfg.HostTag = strings.TrimSpace(cfg.HostTag)
	return cfg, nil
}

// Save writes the configuration file, creating parent directories if needed.
func Save(path string, cfg Config) error {
	if path == "" {
		path = DefaultConfigPath
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	return os.WriteFile(path, data, 0o644)
}
