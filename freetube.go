package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
)

// freetubeRecord is an entry of any of the FreeTube databases. The fields that
// are set tell which one it is from.
type freetubeRecord struct {
	ID      string `json:"_id"`
	Deleted bool   `json:"$$deleted"`

	// Profiles
	Name          string `json:"name"`
	Subscriptions []struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	} `json:"subscriptions"`

	// Subscriptions before profiles were introduced
	ChannelID   string `json:"channelId"`
	ChannelName string `json:"channelName"`
	Profiles    []struct {
		Name string `json:"value"`
	} `json:"profile"`

	// Playlists
	PlaylistName string          `json:"playlistName"`
	Videos       []freetubeVideo `json:"videos"`

	// History
	freetubeVideo
}

type freetubeVideo struct {
	VideoID       string `json:"videoId"`
	Title         string `json:"title"`
	Author        string `json:"author"`
	AuthorID      string `json:"authorId"`
	Published     number `json:"published"`   // milliseconds
	TimeAdded     number `json:"timeAdded"`   // milliseconds, in playlists
	TimeWatched   number `json:"timeWatched"` // milliseconds
	LengthSeconds number `json:"lengthSeconds"`
	ViewCount     number `json:"viewCount"`
	WatchProgress number `json:"watchProgress"` // seconds
}

// number is a JSON number. FreeTube versions differ in how they store unknown
// ones, so anything else counts as 0.
type number int64

func (n *number) UnmarshalJSON(data []byte) error {
	f, err := strconv.ParseFloat(strings.Trim(string(data), `"`), 64)
	if err != nil || math.Abs(f) > 1<<53 { // also false for NaN
		f = 0
	}
	*n = number(f)
	return nil
}

func (v freetubeVideo) video() video {
	out := video{
		ID: v.VideoID, Title: v.Title, Channel: v.Author, ChannelID: v.AuthorID,
		Duration: formatDuration(int64(v.LengthSeconds)), Views: formatViews(int64(v.ViewCount)),
	}
	if v.Published > 0 {
		out.PublishedAt = time.UnixMilli(int64(v.Published)).UTC()
	}
	if v.TimeAdded > 0 {
		out.AddedAt = time.UnixMilli(int64(v.TimeAdded)).UTC()
	}
	if v.TimeWatched > 0 {
		out.WatchedAt = time.UnixMilli(int64(v.TimeWatched)).UTC()
		out.Position = resumePosition(progress{position: int(v.WatchProgress), duration: int(v.LengthSeconds)})
	}
	return out
}

// formatDuration renders seconds like "1:02:03", or as nothing if unknown.
func formatDuration(seconds int64) string {
	if seconds <= 0 {
		return ""
	}
	h, m, s := seconds/3600, seconds/60%60, seconds%60
	if h > 0 {
		return fmt.Sprintf("%d:%02d:%02d", h, m, s)
	}
	return fmt.Sprintf("%d:%02d", m, s)
}

// readFreetube adds the contents of a FreeTube export, or of a database from
// its data directory, to d. It returns false if there is nothing to take over.
func (d *importData) readFreetube(r io.Reader) (bool, error) {
	records, err := freetubeRecords(r)
	if err != nil {
		return false, err
	}
	found := false
	for _, rec := range records {
		switch {
		case rec.PlaylistName != "":
			var p page
			for _, v := range rec.Videos {
				p.addVideo(v.video())
			}
			if rec.ID == "watchLater" || strings.EqualFold(rec.PlaylistName, watchLaterName) {
				// FreeTube appends new videos, here they come first.
				slices.Reverse(p.videos)
				d.watchLater = append(d.watchLater, p.videos...)
			} else {
				d.playlists = append(d.playlists, playlist{Name: rec.PlaylistName, Videos: p.videos})
			}
		case rec.VideoID != "":
			var p page
			p.addVideo(rec.video())
			d.history = append(d.history, p.videos...)
		case rec.Subscriptions != nil:
			for _, s := range rec.Subscriptions {
				d.addSubscription(s.ID, s.Name, rec.Name)
			}
		case rec.ChannelID != "":
			var profiles []string
			for _, p := range rec.Profiles {
				profiles = append(profiles, p.Name)
			}
			d.addSubscription(rec.ChannelID, rec.ChannelName, profiles...)
		default:
			continue
		}
		found = true
	}
	return found, nil
}

// freetubeRecords decodes a sequence of JSON objects, or an array of them as
// exported before FreeTube 0.20. A database is a log, in which later records
// replace or delete earlier ones with the same ID.
func freetubeRecords(r io.Reader) ([]freetubeRecord, error) {
	var records []freetubeRecord
	index := make(map[string]int) // of records by ID
	add := func(rec freetubeRecord) {
		i, exists := index[rec.ID]
		switch {
		case exists && rec.ID != "":
			records[i] = rec
		case !rec.Deleted:
			index[rec.ID] = len(records)
			records = append(records, rec)
		}
	}

	dec := json.NewDecoder(r)
	for {
		var raw json.RawMessage
		if err := dec.Decode(&raw); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			return nil, err
		}
		batch := make([]freetubeRecord, 1)
		var err error
		if bytes.HasPrefix(raw, []byte("[")) {
			err = json.Unmarshal(raw, &batch)
		} else {
			err = json.Unmarshal(raw, &batch[0])
		}
		if err != nil {
			return nil, err
		}
		for _, rec := range batch {
			add(rec)
		}
	}
	return slices.DeleteFunc(records, func(rec freetubeRecord) bool { return rec.Deleted }), nil
}
