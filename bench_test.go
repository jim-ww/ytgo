package main

import (
	"fmt"
	"testing"
	"time"
)

const (
	benchHistory  = 15000 // about 5 MB
	benchChannels = 100
)

// newBenchUI returns a UI with a large library, whose feed is up to date.
func newBenchUI(b *testing.B) *ui {
	b.Helper()
	u := newUI(b, 180, 50)
	now := time.Now().UTC()
	bench := func(prefix string, i int) video {
		return video{
			ID: fmt.Sprintf("%s%010d", prefix, i), Title: fmt.Sprintf("A video with a title of the usual length, number %d", i),
			Channel: fmt.Sprintf("Channel %d", i%benchChannels), ChannelID: fmt.Sprintf("UCxxxxxxxxxxxxxxxxxxxx%02d", i%benchChannels),
			Duration: "12:34", Views: "1,234,567 views", PublishedAt: now.Add(-time.Duration(i) * time.Hour),
			Thumbnail: "https://i.ytimg.com/vi/00000000000/hq720.jpg?sqp=-oaymwEXCNAFEJQDSFryq4qpAwkIARUAAIhCGAE=&rs=AOn4CLB",
		}
	}
	for i := range benchHistory {
		v := bench("h", i)
		v.WatchedAt = now.Add(-time.Duration(i) * time.Minute)
		u.library.History = append(u.library.History, v)
	}
	for i := range 500 {
		u.library.WatchLater = append(u.library.WatchLater, bench("w", i))
	}
	u.feed = nil
	for i := range benchChannels {
		id := fmt.Sprintf("UCxxxxxxxxxxxxxxxxxxxx%02d", i)
		u.library.Subscriptions = append(u.library.Subscriptions, channel{ID: id, Name: "Channel"})
		u.feedChecks[id] = feedCheck{At: now}
	}
	for i := range benchChannels * maxFeedVideos {
		u.feed = append(u.feed, bench("f", i))
	}
	if err := u.library.update(func() {}); err != nil {
		b.Fatal(err)
	}
	u.refreshLibrary()
	u.showFeed(u.feed)
	u.typing = false
	return u
}

func BenchmarkSwitchTab(b *testing.B) {
	u := newBenchUI(b)
	for i, name := range []string{"Search", "Subscriptions", "Playlists", "History"} {
		b.Run(name, func(b *testing.B) {
			for b.Loop() {
				u.openTab(u.tabs()[(i+1)%4])
				u.draw()
				u.openTab(u.tabs()[i])
				u.draw()
			}
		})
	}
}

// Opening the subscriptions shows the feed anew for every channel that is due.
func BenchmarkShowFeed(b *testing.B) {
	u := newBenchUI(b)
	for _, hide := range []bool{false, true} {
		b.Run(fmt.Sprintf("hideWatched=%t", hide), func(b *testing.B) {
			u.hideWatched = hide
			for b.Loop() {
				u.showFeed(u.feed)
			}
		})
	}
}

func BenchmarkSaveLibrary(b *testing.B) {
	u := newBenchUI(b)
	for b.Loop() {
		if err := u.library.update(func() {}); err != nil {
			b.Fatal(err)
		}
	}
}
