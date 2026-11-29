package ui

import (
	"os"
	"path/filepath"
	"testing"
)

func TestConfigRoundTrip(t *testing.T) {
	setConfigHome(t)
	want := DefaultConfig()
	want.Theme, want.Filter, want.Sort, want.Reverse, want.RunningOnly = "ember", "api", "memory", true, true
	want.RefreshSeconds, want.ReadOnly, want.Shell, want.HideSystemRow = 5, true, "/bin/bash", true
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

func TestConfigNormalisesBadValues(t *testing.T) {
	setConfigHome(t)
	path, _ := ConfigPath()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	body := `{"theme":"neon","refresh_seconds":0.1,"warn_percent":90,"critical_percent":50,"sort":"cpu"}`
	if err := os.WriteFile(path, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	got, err := LoadConfig()
	if err != nil {
		t.Fatal(err)
	}
	if got.Theme != "midnight" || got.RefreshSeconds != 2 || got.WarnPercent != 60 || got.CriticalPercent != 85 || got.Sort != "cpu" {
		t.Fatalf("not normalised: %+v", got)
	}
}

func TestPaletteParsingAndCustomFallback(t *testing.T) {
	for in, want := range map[string]int32{"#61d6b4": 0x61d6b4, "61D6B4": 0x61d6b4, "#abc": 0xaabbcc} {
		if c, err := parseHex(in); err != nil || c.Hex() != want {
			t.Errorf("parseHex(%q) = %06x, %v", in, c.Hex(), err)
		}
	}
	for _, bad := range []string{"", "#12345", "#zzzzzz", "#1234567"} {
		if _, err := parseHex(bad); err == nil {
			t.Errorf("parseHex(%q) accepted", bad)
		}
	}
	c := DefaultConfig()
	c.Theme, c.Colors = Custom, Palette{Accent: "#ff00ff", Background: "nonsense"}
	p := paletteFor(c)
	if p.Accent != "#ff00ff" || p.Background != themes["midnight"].Background || p.Critical == "" {
		t.Fatalf("custom palette fallback wrong: %+v", p)
	}
}

func setConfigHome(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("APPDATA", dir)
	t.Setenv("HOME", dir)
	t.Setenv("USERPROFILE", dir)
}
