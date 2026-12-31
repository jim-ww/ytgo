package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// config holds the settings read from config.json.
type config struct {
	DataPath      string `json:"data_path"`      // watch history and saved videos
	ThumbDir      string `json:"thumb_dir"`      // thumbnail cache
	TerminalVideo bool   `json:"terminal_video"` // play video inside the terminal
	SearchHistory bool   `json:"search_history"` // remember searches
}

func defaultConfigPath() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "config.json"
	}
	return filepath.Join(dir, "ytgo", "config.json")
}

func defaultDataPath() string {
	dir := os.Getenv("XDG_DATA_HOME")
	if dir == "" {
		dir = expandHome("~/.local/share")
	}
	return filepath.Join(dir, "ytgo", "data.json")
}

// loadConfig reads the config file at path on top of the defaults. An empty
// path means the default location, where a missing file is not an error.
func loadConfig(path string) (config, error) {
	cfg := config{
		DataPath:      defaultDataPath(),
		ThumbDir:      filepath.Join(os.TempDir(), "ytgo-thumbs"),
		SearchHistory: true,
	}

	optional := path == ""
	if optional {
		path = defaultConfigPath()
	}
	f, err := os.Open(path)
	if optional && errors.Is(err, fs.ErrNotExist) {
		return cfg, nil
	}
	if err != nil {
		return cfg, fmt.Errorf("open config: %w", err)
	}
	defer f.Close()

	dec := json.NewDecoder(f)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&cfg); err != nil {
		return cfg, fmt.Errorf("parse %s: %w", path, err)
	}
	cfg.DataPath = expandHome(cfg.DataPath)
	cfg.ThumbDir = expandHome(cfg.ThumbDir)
	return cfg, nil
}

// expandHome replaces a leading ~ with the user's home directory.
func expandHome(path string) string {
	rest, ok := strings.CutPrefix(path, "~")
	if !ok || (rest != "" && !os.IsPathSeparator(rest[0])) {
		return path
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return path
	}
	return filepath.Join(home, rest)
}
