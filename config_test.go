package main

import (
	"os"
	"path/filepath"
	"strings"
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
	if !cfg.TerminalVideo || !cfg.SearchHistory || cfg.ThumbDir == "" {
		t.Errorf("cfg = %+v", cfg)
	}

	write(`{"search_history": false}`)
	if cfg, err := loadConfig(path); err != nil || cfg.SearchHistory {
		t.Errorf("SearchHistory = %v, %v, want it disabled", cfg.SearchHistory, err)
	}

	write(`{"cookies_file": "~/cookies.txt"}`)
	if cfg, err := loadConfig(path); err != nil || cfg.CookiesFile != filepath.Join(home, "cookies.txt") {
		t.Errorf("CookiesFile = %q, %v", cfg.CookiesFile, err)
	}

	write(`{"cookies_file": "a", "cookies_from_browser": "firefox"}`)
	if _, err := loadConfig(path); err == nil {
		t.Error("no error for two sources of cookies")
	}

	write(`{"max_height": -1}`)
	if _, err := loadConfig(path); err == nil {
		t.Error("no error for a negative height")
	}

	write(`{"thumbnails": "some"}`)
	if _, err := loadConfig(path); err == nil {
		t.Error("no error for unknown thumbnails")
	}

	write(`{"start_tab": "channel"}`)
	if _, err := loadConfig(path); err == nil {
		t.Error("no error for an unknown tab")
	}

	write(`{"play_in_background": "sometimes"}`)
	if _, err := loadConfig(path); err == nil {
		t.Error("no error for an unknown background mode")
	}

	write(`{"typo": 1}`)
	if _, err := loadConfig(path); err == nil {
		t.Error("no error for an unknown key")
	}
	if _, err := loadConfig(filepath.Join(home, "missing.json")); err == nil {
		t.Error("no error for a missing explicit config")
	}
}

func TestReadmeConfig(t *testing.T) {
	readme, err := os.ReadFile("README.md")
	if err != nil {
		t.Fatal(err)
	}
	_, example, _ := strings.Cut(string(readme), "```json\n")
	example, _, ok := strings.Cut(example, "```")
	if !ok {
		t.Fatal("no example config in README.md")
	}
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, []byte(example), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := loadConfig(path); err != nil {
		t.Error(err)
	}
}
