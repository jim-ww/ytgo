package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"iter"
	"os"
	"path/filepath"
	"slices"
	"time"
)

// libraryVersion is the format of the file. It has to be raised when an older
// ytgo could no longer read a new file, or would lose something by saving it.
const libraryVersion = 1

const (
	maxSearches    = 1000
	watchLaterName = "Watch later"
)

// library is the user's local data, stored as JSON. All lists are ordered
// newest first, except for the subscriptions and playlists.
type library struct {
	path   string
	loaded fs.FileInfo // the file as last read or written, if any

	// To look up videos by ID, see index. They are nil after a change.
	watchedAt map[string]int // index into History
	saved     map[string]int // index into WatchLater

	Version int `json:"version"` // 0 in files from before there was one

	History       []video    `json:"history"`
	WatchLater    []video    `json:"watch_later"`
	Searches      []string   `json:"searches"`
	Subscriptions []channel  `json:"subscriptions"`
	Playlists     []playlist `json:"playlists"`

	// How to show them, as the ID of an order.
	HistoryOrder    string `json:"history_order,omitempty"`
	WatchLaterOrder string `json:"watch_later_order,omitempty"`
	FeedOrder       string `json:"feed_order,omitempty"` // empty for the one of the config

	AudioOnly bool `json:"audio_only,omitempty"` // whether to play videos without the picture
}

type playlist struct {
	Name   string  `json:"name"`
	Order  string  `json:"order,omitempty"` // to show it in, as the ID of one
	Videos []video `json:"videos"`
}

func openLibrary(path string) (*library, error) {
	// Saving replaces the file, which must not be a link to it.
	if target, err := filepath.EvalSymlinks(path); err == nil {
		path = target
	}
	l := &library{path: path}
	return l, l.load()
}

// load reads the file, unless it is as this instance left it.
func (l *library) load() error {
	info, err := os.Stat(l.path)
	if err == nil && l.loaded != nil && os.SameFile(info, l.loaded) && info.ModTime().Equal(l.loaded.ModTime()) {
		return nil
	}
	data, err := os.ReadFile(l.path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read library: %w", err)
	}
	fresh := library{path: l.path, loaded: info}
	if err := json.Unmarshal(data, &fresh); err != nil {
		return fmt.Errorf("parse %s: %w", l.path, err)
	}
	if fresh.Version > libraryVersion {
		return fmt.Errorf("%s was saved by a newer version of ytgo, please update", l.path)
	}
	*l = fresh
	for videos := range l.lists() {
		setDates(videos, time.Now()) // of those saved before ytgo did that
	}
	return nil
}

// update applies change on top of the current file contents, so that several
// running instances do not overwrite each other's additions.
func (l *library) update(change func()) error {
	unlock, err := lockFile(l.path + ".lock")
	if err != nil {
		return fmt.Errorf("lock library: %w", err)
	}
	defer unlock()
	if err := l.load(); err != nil {
		return err
	}
	l.loaded = nil // until saved
	change()
	l.watchedAt, l.saved = nil, nil
	l.Version = libraryVersion
	data, err := json.Marshal(l)
	if err != nil {
		return err
	}
	if err := replaceFile(l.path, data, true); err != nil {
		return fmt.Errorf("save library: %w", err)
	}
	l.loaded, err = os.Stat(l.path)
	return err
}

func (l *library) addHistory(v video) error {
	return l.update(func() {
		v.WatchedAt = time.Now().UTC()
		v.AddedAt, v.Position = time.Time{}, 0
		if watched := l.watched(v.ID); watched != nil {
			v.Position = watched.Position
		}
		l.History = append([]video{v}, without(l.History, idSet([]video{v}))...)
	})
}

// restoreHistory puts videos back to where they were in the history, except for
// those that have been watched again.
func (l *library) restoreHistory(videos ...video) error {
	return l.update(func() {
		for _, v := range without(videos, idSet(l.History)) {
			i := slices.IndexFunc(l.History, func(other video) bool { return other.WatchedAt.Before(v.WatchedAt) })
			if i < 0 {
				i = len(l.History)
			}
			l.History = slices.Insert(l.History, i, v)
		}
	})
}

// setInfo updates the title and channel name of a video wherever it is listed.
func (l *library) setInfo(id, title, channel string) error {
	return l.update(func() {
		for videos := range l.lists() {
			for i := range videos {
				if videos[i].ID == id {
					videos[i].Title, videos[i].Channel = title, channel
				}
			}
		}
	})
}

// lists yields the history and all playlists.
func (l *library) lists() iter.Seq[[]video] {
	return func(yield func([]video) bool) {
		if !yield(l.History) || !yield(l.WatchLater) {
			return
		}
		for _, p := range l.Playlists {
			if !yield(p.Videos) {
				return
			}
		}
	}
}

func (l *library) videoIDs() map[string]bool {
	ids := make(map[string]bool)
	for videos := range l.lists() {
		for _, v := range videos {
			ids[v.ID] = true
		}
	}
	return ids
}

// setPosition remembers where to resume a video of the history.
func (l *library) setPosition(id string, position int) error {
	if v := l.watched(id); v == nil || v.Position == position {
		return nil
	}
	return l.update(func() {
		if v := l.watched(id); v != nil {
			v.Position = position
		}
	})
}

func (l *library) removeHistory(videos ...video) error {
	return l.update(func() { l.History = without(l.History, idSet(videos)) })
}

func (l *library) addSearch(query string) error {
	return l.update(func() {
		others := slices.DeleteFunc(l.Searches, func(s string) bool { return s == query })
		l.Searches = append([]string{query}, others...)
		l.Searches = l.Searches[:min(len(l.Searches), maxSearches)]
	})
}

// justAdded returns videos as they are to be stored in a playlist.
func justAdded(videos []video) []video {
	videos = slices.Clone(videos)
	for i := range videos {
		v := &videos[i]
		v.AddedAt, v.WatchedAt, v.Position = time.Now().UTC(), time.Time{}, 0
	}
	return videos
}

// playlist returns the videos of the playlist with the given name, which may be
// watchLaterName, or nil if there is none.
func (l *library) playlist(name string) *[]video {
	if name == watchLaterName {
		return &l.WatchLater
	}
	for i := range l.Playlists {
		if l.Playlists[i].Name == name {
			return &l.Playlists[i].Videos
		}
	}
	return nil
}

// playlistOrder is like playlist, for the order to show it in.
func (l *library) playlistOrder(name string) *string {
	if name == watchLaterName {
		return &l.WatchLaterOrder
	}
	for i := range l.Playlists {
		if l.Playlists[i].Name == name {
			return &l.Playlists[i].Order
		}
	}
	return nil
}

// restoreToPlaylist undoes the removal of videos from a playlist.
func (l *library) restoreToPlaylist(name string, removed []placed) error {
	return l.update(func() {
		if videos := l.playlist(name); videos != nil {
			*videos = putBack(*videos, removed)
		}
	})
}

// addToPlaylist appends videos to a playlist, creating it if necessary. Those to
// watch later come first instead.
func (l *library) addToPlaylist(name string, added ...video) error {
	added = justAdded(added)
	return l.update(func() {
		if name == watchLaterName {
			l.WatchLater = append(added, without(l.WatchLater, idSet(added))...)
			return
		}
		if l.playlist(name) == nil {
			l.Playlists = append(l.Playlists, playlist{Name: name})
		}
		videos := l.playlist(name)
		*videos = appendNew(*videos, added)
	})
}

func (l *library) createPlaylist(name string) error {
	return l.update(func() {
		if l.playlist(name) == nil {
			l.Playlists = append(l.Playlists, playlist{Name: name})
		}
	})
}

func errPlaylistExists(name string) error {
	return fmt.Errorf("there already is a playlist named %s", name)
}

// newPlaylist creates a playlist with the given videos.
func (l *library) newPlaylist(name string, videos []video) error {
	exists := false
	err := l.update(func() {
		if exists = l.playlist(name) != nil; exists {
			return
		}
		l.Playlists = append(l.Playlists, playlist{Name: name, Videos: justAdded(videos)})
	})
	if exists {
		return errPlaylistExists(name)
	}
	return err
}

func (l *library) deletePlaylist(name string) error {
	return l.update(func() {
		l.Playlists = slices.DeleteFunc(l.Playlists, func(p playlist) bool { return p.Name == name })
	})
}

func (l *library) renamePlaylist(name, newName string) error {
	if newName != name && l.playlist(newName) != nil {
		return errPlaylistExists(newName)
	}
	return l.update(func() {
		for i := range l.Playlists {
			if l.Playlists[i].Name == name {
				l.Playlists[i].Name = newName
			}
		}
	})
}

func (l *library) removeFromPlaylist(name string, removed ...video) error {
	return l.update(func() {
		if videos := l.playlist(name); videos != nil {
			*videos = without(*videos, idSet(removed))
		}
	})
}

type mergeStats struct{ subscriptions, tags, history, playlists, playlistVideos int }

// merge adds what d has and l does not.
func (l *library) merge(d importData) (mergeStats, error) {
	var added mergeStats
	err := l.update(func() {
		for _, ch := range d.subscriptions {
			if !l.isSubscribed(ch.ID) {
				l.Subscriptions = append(l.Subscriptions, channel{ID: ch.ID, Name: ch.Name})
				added.subscriptions++
			}
			sub := l.subscription(ch.ID)
			for _, tag := range ch.Tags {
				if !slices.Contains(sub.Tags, tag) {
					sub.Tags = append(sub.Tags, tag)
					added.tags++
				}
			}
		}

		// Of videos in both, keep the last time they were watched.
		before := len(l.History)
		for i := range l.History {
			if l.History[i].WatchedAt.IsZero() { // from before this was recorded
				l.History[i].WatchedAt = time.Now().UTC()
			}
		}
		l.History = append(l.History, d.history...)
		slices.SortStableFunc(l.History, func(a, b video) int { return b.WatchedAt.Compare(a.WatchedAt) })
		l.History = appendNew(nil, l.History)
		added.history = len(l.History) - before

		addTo := func(videos *[]video, more []video) {
			before := len(*videos)
			*videos = appendNew(*videos, more)
			added.playlistVideos += len(*videos) - before
		}
		addTo(&l.WatchLater, d.watchLater)
		for _, p := range d.playlists {
			if l.playlist(p.Name) == nil {
				l.Playlists = append(l.Playlists, playlist{Name: p.Name})
				added.playlists++
			}
			addTo(l.playlist(p.Name), p.Videos)
		}
	})
	return added, err
}

// appendNew appends those videos of more that are not in videos yet.
func appendNew(videos, more []video) []video {
	seen := make(map[string]bool, len(videos)+len(more))
	for _, v := range videos {
		seen[v.ID] = true
	}
	for _, v := range more {
		if !seen[v.ID] {
			seen[v.ID] = true
			videos = append(videos, v)
		}
	}
	return videos
}

func (l *library) setSubscribed(ch channel, subscribed bool) error {
	return l.update(func() {
		l.Subscriptions = slices.DeleteFunc(l.Subscriptions, func(s channel) bool { return s.ID == ch.ID })
		if subscribed {
			l.Subscriptions = append(l.Subscriptions, ch)
		}
	})
}

// subscription returns the subscribed channel with the given ID, or nil.
func (l *library) subscription(channelID string) *channel {
	for i := range l.Subscriptions {
		if l.Subscriptions[i].ID == channelID {
			return &l.Subscriptions[i]
		}
	}
	return nil
}

func (l *library) isSubscribed(channelID string) bool { return l.subscription(channelID) != nil }

// tags returns the tags in use, sorted.
func (l *library) tags() []string {
	var tags []string
	for _, ch := range l.Subscriptions {
		tags = append(tags, ch.Tags...)
	}
	slices.Sort(tags)
	return slices.Compact(tags)
}

// addTag tags a channel, subscribing to it if necessary.
func (l *library) addTag(ch channel, tag string) error {
	return l.update(func() {
		if !l.isSubscribed(ch.ID) {
			l.Subscriptions = append(l.Subscriptions, channel{ID: ch.ID, Name: ch.Name})
		}
		if sub := l.subscription(ch.ID); !slices.Contains(sub.Tags, tag) {
			sub.Tags = append(sub.Tags, tag)
		}
	})
}

func (l *library) removeTag(channelID, tag string) error {
	return l.update(func() {
		if sub := l.subscription(channelID); sub != nil {
			sub.Tags = slices.DeleteFunc(sub.Tags, func(t string) bool { return t == tag })
		}
	})
}

// watched returns the entry of a video in the history, or nil.
func (l *library) watched(id string) *video {
	if l.watchedAt == nil {
		l.watchedAt = index(l.History)
	}
	if i, ok := l.watchedAt[id]; ok {
		return &l.History[i]
	}
	return nil
}

func (l *library) isSaved(id string) bool {
	if l.saved == nil {
		l.saved = index(l.WatchLater)
	}
	_, ok := l.saved[id]
	return ok
}

// index returns where in videos each ID comes first.
func index(videos []video) map[string]int {
	at := make(map[string]int, len(videos))
	for i, v := range videos {
		if _, ok := at[v.ID]; !ok {
			at[v.ID] = i
		}
	}
	return at
}

// without returns a copy of videos that lacks the one with the given ID.
// without returns a copy of videos that lacks those with the given IDs.
func without(videos []video, ids map[string]bool) []video {
	return slices.DeleteFunc(slices.Clone(videos), func(v video) bool { return ids[v.ID] })
}

// writeFile atomically replaces the file at path, creating parent directories.
func writeFile(path string, data []byte) error { return replaceFile(path, data, false) }

// replaceFile is writeFile that can also sync, for the file to be complete even
// if the system crashes. That is slow and only for what cannot be lost.
func replaceFile(path string, data []byte, sync bool) error {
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
	if err == nil && sync {
		err = tmp.Sync()
	}
	if err := errors.Join(err, tmp.Close()); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
