package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// config holds the settings read from config.json.
type config struct {
	DataPath      string `json:"data_path"`      // watch history and saved videos
	ThumbDir      string `json:"thumb_dir"`      // thumbnail cache
	ThumbCacheMB  int    `json:"thumb_cache_mb"` // its limit
	Thumbnails    string `json:"thumbnails"`     // one of thumbModes
	TerminalVideo bool   `json:"terminal_video"` // play video inside the terminal
	SearchHistory bool   `json:"search_history"` // remember searches
	Resume        bool   `json:"resume"`         // continue videos where they were stopped

	VideosPerChannel int    `json:"videos_per_channel"` // in the subscription feed, up to 15
	FeedSort         string `json:"feed_sort"`          // one of feedOrders
	HideWatched      bool   `json:"hide_watched"`       // in the subscription feed

	VideoDir     string `json:"video_dir"`      // where to keep videos
	VideoCacheMB int    `json:"video_cache_mb"` // for how many to keep, 0 for none

	DownloadDir string `json:"download_dir"` // where to save videos for good

	StartTab         string `json:"start_tab"`          // one of startTabs
	PlayInBackground string `json:"play_in_background"` // after quitting, one of backgroundModes

	MaxHeight int `json:"max_height"` // of videos in pixels, 0 for any

	// Cookies to play videos with, either from a file in Netscape format or
	// from a browser, as in yt-dlp --cookies-from-browser.
	CookiesFile        string `json:"cookies_file"`
	CookiesFromBrowser string `json:"cookies_from_browser"`
}

// backgroundModes are the values of play_in_background, the first one being the
// default.
var backgroundModes = []string{"ask", "always", "never"}

// startTabs are the values of start_tab, in the order of app.tabs. The first one
// is the default.
var startTabs = []string{"search", "subscriptions", "playlists", "history", "queue"}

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

func defaultCacheDir(name string) string {
	dir, err := os.UserCacheDir()
	if err != nil {
		dir = os.TempDir()
	}
	return filepath.Join(dir, "ytgo", name)
}

// loadConfig reads the config file at path on top of the defaults. An empty
// path means the default location, where a missing file is not an error.
func loadConfig(path string) (config, error) {
	cfg := config{
		DataPath:         defaultDataPath(),
		ThumbDir:         defaultCacheDir("thumbnails"),
		VideoDir:         defaultCacheDir("videos"),
		VideoCacheMB:     4096,
		DownloadDir:      expandHome("~/Downloads"),
		ThumbCacheMB:     200,
		Thumbnails:       thumbModes[0],
		MaxHeight:        1080,
		SearchHistory:    true,
		Resume:           true,
		VideosPerChannel: maxFeedVideos,
		FeedSort:         feedOrders[0],
		StartTab:         startTabs[0],
		PlayInBackground: backgroundModes[0],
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
	if cfg.VideosPerChannel < 1 || cfg.VideosPerChannel > maxFeedVideos {
		return cfg, fmt.Errorf("%s: videos_per_channel must be between 1 and %d", path, maxFeedVideos)
	}
	if cfg.MaxHeight < 0 || cfg.VideoCacheMB < 0 || cfg.ThumbCacheMB < 0 {
		return cfg, fmt.Errorf("%s: max_height, video_cache_mb and thumb_cache_mb must not be negative", path)
	}
	if !slices.Contains(thumbModes, cfg.Thumbnails) {
		return cfg, fmt.Errorf("%s: thumbnails must be one of %s", path, strings.Join(thumbModes, ", "))
	}
	if !slices.Contains(feedOrders, cfg.FeedSort) {
		return cfg, fmt.Errorf("%s: feed_sort must be one of %s", path, strings.Join(feedOrders, ", "))
	}
	if !slices.Contains(startTabs, cfg.StartTab) {
		return cfg, fmt.Errorf("%s: start_tab must be one of %s", path, strings.Join(startTabs, ", "))
	}
	if !slices.Contains(backgroundModes, cfg.PlayInBackground) {
		return cfg, fmt.Errorf("%s: play_in_background must be one of %s", path, strings.Join(backgroundModes, ", "))
	}
	if cfg.CookiesFile != "" && cfg.CookiesFromBrowser != "" {
		// yt-dlp would overwrite the file with the cookies of the browser.
		return cfg, fmt.Errorf("%s: set either cookies_file or cookies_from_browser", path)
	}
	cfg.DataPath = expandHome(cfg.DataPath)
	cfg.ThumbDir = expandHome(cfg.ThumbDir)
	cfg.VideoDir = expandHome(cfg.VideoDir)
	cfg.DownloadDir = expandHome(cfg.DownloadDir)
	cfg.CookiesFile = expandHome(cfg.CookiesFile)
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
