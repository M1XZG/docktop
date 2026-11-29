package ui

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

type Config struct {
	Theme           string  `json:"theme"`
	Colors          Palette `json:"colors"`
	Filter          string  `json:"filter"`
	Sort            string  `json:"sort"`
	Reverse         bool    `json:"reverse"`
	RunningOnly     bool    `json:"running_only"`
	RefreshSeconds  float64 `json:"refresh_seconds"`
	ReadOnly        bool    `json:"read_only"`
	Shell           string  `json:"shell,omitempty"`
	HideSystemRow   bool    `json:"hide_system_row"`
	SquareBorders   bool    `json:"square_borders"`
	WarnPercent     float64 `json:"warn_percent"`
	CriticalPercent float64 `json:"critical_percent"`
}

const (
	MinRefresh, MaxRefresh = 0.5, 60.0
)

var sorts = []string{"name", "cpu", "memory", "network", "state"}

func ValidSort(s string) bool {
	for _, name := range sorts {
		if name == s {
			return true
		}
	}
	return false
}

func DefaultConfig() Config {
	return Config{Theme: "midnight", Colors: themes["midnight"], Sort: "name", RefreshSeconds: 2, Shell: "/bin/sh",
		WarnPercent: 60, CriticalPercent: 85}
}

// normalise repairs out-of-range values so a hand-edited file cannot break
// the dashboard.
func (c *Config) normalise() {
	d := DefaultConfig()
	if c.Shell == "" {
		c.Shell = d.Shell
	}
	if !ValidSort(c.Sort) {
		c.Sort = d.Sort
	}
	if !ValidTheme(c.Theme) {
		c.Theme = d.Theme
	}
	if c.RefreshSeconds < MinRefresh || c.RefreshSeconds > MaxRefresh {
		c.RefreshSeconds = d.RefreshSeconds
	}
	if c.WarnPercent <= 0 || c.WarnPercent >= 100 {
		c.WarnPercent = d.WarnPercent
	}
	if c.CriticalPercent <= c.WarnPercent || c.CriticalPercent > 100 {
		c.CriticalPercent = d.CriticalPercent
		if c.CriticalPercent <= c.WarnPercent {
			c.WarnPercent, c.CriticalPercent = d.WarnPercent, d.CriticalPercent
		}
	}
}

// ConfigPath is ~/.config/docktop/config.json on every platform, or under
// $XDG_CONFIG_HOME when that is set.
func ConfigPath() (string, error) {
	if dir := os.Getenv("XDG_CONFIG_HOME"); filepath.IsAbs(dir) {
		return filepath.Join(dir, "docktop", "config.json"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".config", "docktop", "config.json"), nil
}

// legacyConfigPath is where versions up to 0.3 saved preferences.
func legacyConfigPath() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "docktop", "config.json")
}

func LoadConfig() (Config, error) {
	c := DefaultConfig()
	path, err := ConfigPath()
	if err != nil {
		return c, err
	}
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		if legacy := legacyConfigPath(); legacy != "" && legacy != path {
			data, err = os.ReadFile(legacy)
		}
	}
	if os.IsNotExist(err) {
		return c, nil
	}
	if err != nil {
		return c, err
	}
	if err = json.Unmarshal(data, &c); err != nil {
		return DefaultConfig(), fmt.Errorf("%s: %w", path, err)
	}
	c.normalise()
	return c, nil
}

func SaveConfig(c Config) error {
	path, err := ConfigPath()
	if err != nil {
		return err
	}
	if err = os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	temp, err := os.CreateTemp(filepath.Dir(path), "config-*.json")
	if err != nil {
		return err
	}
	defer os.Remove(temp.Name())
	if _, err = temp.Write(append(data, '\n')); err != nil {
		temp.Close()
		return err
	}
	if err = temp.Close(); err != nil {
		return err
	}
	if err = os.Rename(temp.Name(), path); err != nil {
		return fmt.Errorf("saving config: %w", err)
	}
	return nil
}
