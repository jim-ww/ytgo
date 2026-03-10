package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadConfig(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	path := filepath.Join(home, "config.json")
	write := func(s string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	write(`{"data_path": "~/data.json", "terminal_video": true}`)
	cfg, err := loadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(home, "data.json"); cfg.DataPath != want {
		t.Errorf("DataPath = %q, want %q", cfg.DataPath, want)
	}
	if !cfg.TerminalVideo || cfg.ThumbDir == "" {
		t.Errorf("cfg = %+v", cfg)
	}

	write(`{"typo": 1}`)
	if _, err := loadConfig(path); err == nil {
		t.Error("no error for an unknown key")
	}
	if _, err := loadConfig(filepath.Join(home, "missing.json")); err == nil {
		t.Error("no error for a missing explicit config")
	}
}
