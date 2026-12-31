package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
)

const maxHistory = 1000

// library is the user's local data, stored as JSON. All lists are ordered
// newest first, except for the subscriptions.
type library struct {
	path string

	History       []video   `json:"history"`
	WatchLater    []video   `json:"watch_later"`
	Searches      []string  `json:"searches"`
	Subscriptions []channel `json:"subscriptions"`
}

func openLibrary(path string) (*library, error) {
	l := &library{path: path}
	return l, l.load()
}

func (l *library) load() error {
	data, err := os.ReadFile(l.path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read library: %w", err)
	}
	fresh := library{path: l.path}
	if err := json.Unmarshal(data, &fresh); err != nil {
		return fmt.Errorf("parse %s: %w", l.path, err)
	}
	*l = fresh
	return nil
}

// update applies change on top of the current file contents, so that several
// running instances do not overwrite each other's additions.
func (l *library) update(change func()) error {
	if err := l.load(); err != nil {
		return err
	}
	change()
	data, err := json.MarshalIndent(l, "", "  ")
	if err != nil {
		return err
	}
	if err := writeFile(l.path, data); err != nil {
		return fmt.Errorf("save library: %w", err)
	}
	return nil
}

func (l *library) addHistory(v video) error {
	return l.update(func() {
		l.History = append([]video{v}, without(l.History, v.ID)...)
		l.History = l.History[:min(len(l.History), maxHistory)]
	})
}

func (l *library) removeHistory(id string) error {
	return l.update(func() { l.History = without(l.History, id) })
}

func (l *library) addSearch(query string) error {
	return l.update(func() {
		others := slices.DeleteFunc(l.Searches, func(s string) bool { return s == query })
		l.Searches = append([]string{query}, others...)
		l.Searches = l.Searches[:min(len(l.Searches), maxHistory)]
	})
}

// setWatchLater saves v for later, or removes it.
func (l *library) setWatchLater(v video, saved bool) error {
	return l.update(func() {
		l.WatchLater = without(l.WatchLater, v.ID)
		if saved {
			l.WatchLater = append([]video{v}, l.WatchLater...)
		}
	})
}

func (l *library) setSubscribed(ch channel, subscribed bool) error {
	return l.update(func() {
		l.Subscriptions = slices.DeleteFunc(l.Subscriptions, func(s channel) bool { return s.ID == ch.ID })
		if subscribed {
			l.Subscriptions = append(l.Subscriptions, ch)
		}
	})
}

func (l *library) isSubscribed(channelID string) bool {
	return slices.ContainsFunc(l.Subscriptions, func(ch channel) bool { return ch.ID == channelID })
}

func (l *library) isWatched(id string) bool {
	return slices.ContainsFunc(l.History, func(v video) bool { return v.ID == id })
}

func (l *library) isSaved(id string) bool {
	return slices.ContainsFunc(l.WatchLater, func(v video) bool { return v.ID == id })
}

func without(videos []video, id string) []video {
	return slices.DeleteFunc(videos, func(v video) bool { return v.ID == id })
}

// writeFile atomically replaces the file at path, creating parent directories.
func writeFile(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())

	_, err = tmp.Write(data)
	if err := errors.Join(err, tmp.Close()); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
