package main

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"slices"
)

// importData is what can be taken over from other programs.
type importData struct {
	subscriptions []channel
	history       []video
	watchLater    []video
	playlists     []playlist
}

var channelID = regexp.MustCompile(`^UC[\w-]{22}$`)

// addSubscription adds a channel, with the profiles it is in as tags.
func (d *importData) addSubscription(id, name string, profiles ...string) {
	if !channelID.MatchString(id) {
		return
	}
	// The main profile holds all channels.
	tags := slices.DeleteFunc(slices.Clone(profiles), func(p string) bool { return p == "" || p == "All Channels" })
	d.subscriptions = append(d.subscriptions, channel{ID: id, Name: cmp.Or(name, id), Tags: tags})
}

// read adds the contents of a file, whose format it finds out. It returns false
// if there is nothing to take over.
func (d *importData) read(data []byte) (bool, error) {
	data = bytes.TrimSpace(bytes.TrimPrefix(data, []byte("\ufeff")))
	switch {
	case len(data) == 0:
		return false, nil
	case bytes.Contains(data[:min(len(data), 1000)], []byte("<opml")):
		return d.readOPML(data)
	case bytes.HasPrefix(data, []byte("<")):
		return false, errors.New("HTML is not supported, choose JSON for the history when exporting it")
	case bytes.HasPrefix(data, []byte("{")), bytes.HasPrefix(data, []byte("[")):
		if d.readTakeoutHistory(data) {
			return true, nil
		}
		return d.readFreetube(bytes.NewReader(data))
	}
	if !d.readTakeoutSubscriptions(bytes.NewReader(data)) {
		return false, errors.New("not a file from FreeTube, Google Takeout or an OPML list")
	}
	return true, nil
}

// importFiles merges files into the library and reports to w. It changes
// nothing unless all files can be read.
func importFiles(w io.Writer, lib *library, paths []string) error {
	if len(paths) == 0 {
		return errors.New("no files to import")
	}
	var data importData
	for _, path := range paths {
		content, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		found, err := data.read(content)
		if err != nil {
			return fmt.Errorf("cannot import %s: %w", path, err)
		}
		if !found {
			fmt.Fprintf(w, "Skipped %s, it has no subscriptions, history or playlists\n", path)
		}
	}

	added, err := lib.merge(data)
	if err != nil {
		return err
	}
	fmt.Fprintf(w, "New subscriptions: %d\nNew tags on channels: %d\nNew videos in history: %d\nNew playlists: %d\nNew videos in playlists: %d\n",
		added.subscriptions, added.tags, added.history, added.playlists, added.playlistVideos)
	return nil
}
