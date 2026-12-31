package main

import (
	"encoding/csv"
	"encoding/json"
	"errors"
	"io"
	"net/url"
	"path"
	"strings"
	"time"
	"unicode"
)

// takeoutEntry is a part of the watch history as exported by Google Takeout.
type takeoutEntry struct {
	Title     string `json:"title"` // like "Watched Some video"
	URL       string `json:"titleUrl"`
	Subtitles []struct {
		Name string `json:"name"`
		URL  string `json:"url"`
	} `json:"subtitles"` // the channel
	Time    time.Time         `json:"time"`
	Details []json.RawMessage `json:"details"` // only of ads
}

// video returns what e is about, or false if it is something else than a
// video on YouTube, like an ad, a post, or a song on YouTube Music.
func (e takeoutEntry) video() (video, bool) {
	u, err := url.Parse(e.URL)
	if err != nil || strings.TrimPrefix(u.Hostname(), "www.") != "youtube.com" || u.Path != "/watch" || len(e.Details) > 0 {
		return video{}, false
	}
	v := video{ID: u.Query().Get("v"), Title: e.Title, WatchedAt: e.Time.UTC()}
	if len(e.Subtitles) > 0 {
		v.Channel = e.Subtitles[0].Name
		if id := path.Base(e.Subtitles[0].URL); channelID.MatchString(id) {
			v.ChannelID = id
		}
	}
	return v, videoID.MatchString(v.ID) && !e.Time.IsZero()
}

// readTakeoutHistory adds a watch history. It returns false if data is
// something else.
func (d *importData) readTakeoutHistory(data []byte) bool {
	var entries []takeoutEntry
	if json.Unmarshal(data, &entries) != nil {
		return false
	}
	var videos []video
	for _, e := range entries {
		if v, ok := e.video(); ok {
			videos = append(videos, v)
		}
	}
	trimWatched(videos)
	for _, v := range videos {
		// Without a title, the video was private or gone already.
		if !strings.HasPrefix(v.Title, "https://") {
			d.history = append(d.history, v)
		}
	}
	return len(videos) > 0
}

// trimWatched removes the words around the titles of a watch history, which are
// "Watched" in the language of the account. They are what all have in common.
func trimWatched(videos []video) {
	const enough = 10 // for it not to be a coincidence
	if len(videos) < enough {
		for i := range videos {
			videos[i].Title = strings.TrimPrefix(videos[i].Title, "Watched ")
		}
		return
	}
	prefix, suffix := videos[0].Title, videos[0].Title
	for _, v := range videos[1:] {
		for !strings.HasPrefix(v.Title, prefix) {
			prefix = prefix[:len(prefix)-1]
		}
		for !strings.HasSuffix(v.Title, suffix) {
			suffix = suffix[1:]
		}
	}
	// Only whole words
	prefix = strings.TrimRightFunc(prefix, func(r rune) bool { return !unicode.IsSpace(r) })
	if i := strings.IndexFunc(suffix, unicode.IsSpace); i >= 0 {
		suffix = suffix[i:]
	} else {
		suffix = ""
	}
	for i, v := range videos {
		if len(v.Title) > len(prefix)+len(suffix) {
			videos[i].Title = strings.TrimSpace(v.Title[len(prefix) : len(v.Title)-len(suffix)])
		}
	}
}

// readTakeoutSubscriptions adds the channels of a CSV file with their ID, URL
// and name. The header depends on the language of the account. It returns false
// if there are none.
func (d *importData) readTakeoutSubscriptions(r io.Reader) bool {
	rows := csv.NewReader(r)
	rows.FieldsPerRecord = -1
	rows.LazyQuotes = true
	found := false
	for {
		row, err := rows.Read()
		if err != nil { // the end, or not a CSV file
			return found && errors.Is(err, io.EOF)
		}
		if id := strings.TrimSpace(row[0]); len(row) >= 3 && channelID.MatchString(id) {
			d.addSubscription(id, strings.TrimSpace(row[2]))
			found = true
		}
	}
}
