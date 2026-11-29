package ui

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

type Config struct {
	Theme       string `json:"theme"`
	Filter      string `json:"filter"`
	Sort        string `json:"sort"`
	Reverse     bool   `json:"reverse"`
	RunningOnly bool   `json:"running_only"`
}

var sorts = []string{"name", "cpu", "memory", "network", "state"}

func validSort(s string) bool {
	for _, name := range sorts {
		if name == s {
			return true
		}
	}
	return false
}
func ConfigPath() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "docktop", "config.json"), nil
}
func LoadConfig() (Config, error) {
	c := Config{Theme: "midnight", Sort: "name"}
	path, err := ConfigPath()
	if err != nil {
		return c, err
	}
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return c, nil
	}
	if err != nil {
		return c, err
	}
	if err = json.Unmarshal(data, &c); err != nil {
		return c, err
	}
	if !validSort(c.Sort) {
		c.Sort = "name"
	}
	if c.Theme != "midnight" && c.Theme != "ember" {
		c.Theme = "midnight"
	}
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
	if _, err = temp.Write(data); err != nil {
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
