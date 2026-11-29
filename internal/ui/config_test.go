package ui

import (
	"os"
	"path/filepath"
	"testing"
)

func TestConfigRoundTrip(t *testing.T) {
	setConfigHome(t)
	want := Config{Theme: "ember", Filter: "api", Sort: "memory", Reverse: true, RunningOnly: true}
	if err := SaveConfig(want); err != nil {
		t.Fatal(err)
	}
	got, err := LoadConfig()
	if err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Fatalf("loaded %#v, want %#v", got, want)
	}
}

func TestConfigRejectsInvalidSort(t *testing.T) {
	setConfigHome(t)
	path, err := ConfigPath()
	if err != nil {
		t.Fatal(err)
	}

	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(`{"sort":"arbitrary","theme":"midnight"}`), 0600); err != nil {
		t.Fatal(err)
	}
	got, err := LoadConfig()
	if err != nil {
		t.Fatal(err)
	}
	if got.Sort != "name" {
		t.Fatalf("invalid sort normalized to %q, want name", got.Sort)
	}
}

func setConfigHome(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("APPDATA", dir)
}
