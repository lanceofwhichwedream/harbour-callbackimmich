package config

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
)

type Config struct {
	ServerURL           string   `json:"server_url"`
	APIKey              string   `json:"api_key"`
	Directories         []string `json:"directories"`
	WiFiOnly            bool     `json:"wifi_only"`
	ChargingOnly        bool     `json:"charging_only"`
	MinBattery          int      `json:"min_battery"`
	ScanIntervalMinutes int      `json:"scan_interval_minutes"`
	InsecureSkipVerify  bool     `json:"insecure_skip_verify"`
}

func DefaultDirectories(home string) []string {
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	return []string{
		filepath.Join(home, "Pictures", "Camera"),
		filepath.Join(home, "Pictures", "Screenshots"),
		filepath.Join(home, "Videos"),
		filepath.Join(home, "android_storage", "DCIM"),
	}
}

func Default() Config {
	home, _ := os.UserHomeDir()
	return Config{
		Directories:         DefaultDirectories(home),
		WiFiOnly:            true,
		ChargingOnly:        false,
		MinBattery:          20,
		ScanIntervalMinutes: 30,
		InsecureSkipVerify:  false,
	}
}

func ConfigPath() string {
	if p := os.Getenv("CALLBACK_IMMICH_CONFIG"); p != "" {
		return p
	}
	dir, err := os.UserConfigDir()
	if err != nil || dir == "" {
		home, _ := os.UserHomeDir()
		dir = filepath.Join(home, ".config")
	}
	return filepath.Join(dir, "callback-immich", "config.json")
}

func StateDir() string {
	if p := os.Getenv("CALLBACK_IMMICH_STATE_DIR"); p != "" {
		return p
	}
	home, _ := os.UserHomeDir()
	if xdg := os.Getenv("XDG_DATA_HOME"); xdg != "" {
		return filepath.Join(xdg, "callback-immich")
	}
	return filepath.Join(home, ".local", "share", "callback-immich")
}

func DaemonSocketPath() string {
	if p := os.Getenv("CALLBACK_IMMICH_DAEMON_SOCK"); p != "" {
		return p
	}
	if rt := os.Getenv("XDG_RUNTIME_DIR"); rt != "" {
		return filepath.Join(rt, "callback-immichd.sock")
	}
	return filepath.Join(os.TempDir(), "callback-immichd.sock")
}

func Load(path string) (Config, error) {
	cfg := Default()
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
	cfg.Normalize()
	return cfg, nil
}

func Save(path string, cfg Config) error {
	cfg.Normalize()
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	tmp, err := os.CreateTemp(dir, ".config-*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()
	if err := tmp.Chmod(0600); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return err
	}
	cleanup = false
	return nil
}

func (c *Config) Normalize() {
	c.ServerURL = strings.TrimRight(strings.TrimSpace(c.ServerURL), "/")
	c.APIKey = strings.TrimSpace(c.APIKey)
	if c.MinBattery < 0 {
		c.MinBattery = 0
	}
	if c.MinBattery > 95 {
		c.MinBattery = 95
	}
	if c.ScanIntervalMinutes < 5 {
		c.ScanIntervalMinutes = 5
	}
	if c.ScanIntervalMinutes > 1440 {
		c.ScanIntervalMinutes = 1440
	}
	home, _ := os.UserHomeDir()
	seen := make(map[string]bool, len(c.Directories))
	clean := make([]string, 0, len(c.Directories))
	for _, d := range c.Directories {
		d = strings.TrimSpace(d)
		if d == "" {
			continue
		}
		if d == "~" && home != "" {
			d = home
		} else if strings.HasPrefix(d, "~/") && home != "" {
			d = filepath.Join(home, d[2:])
		}
		d = filepath.Clean(d)
		if !seen[d] {
			seen[d] = true
			clean = append(clean, d)
		}
	}
	c.Directories = clean
}
