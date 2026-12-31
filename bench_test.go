package main

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"path/filepath"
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

func BenchmarkSixel(b *testing.B) {
	thumbs := newThumbnails(config{ThumbDir: b.TempDir(), Thumbnails: "saved"})
	src := image.NewRGBA(image.Rect(0, 0, 720, 404))
	for i := range 720 * 404 {
		x, y := i%720, i/720
		src.Set(x, y, color.RGBA{uint8(x*y/97 + x), uint8(x ^ y), uint8(y*3 - x/2), 255})
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, src, nil); err != nil {
		b.Fatal(err)
	}
	v := testVideo(1)
	if err := writeFile(filepath.Join(thumbs.dir, v.ID), buf.Bytes()); err != nil {
		b.Fatal(err)
	}
	for _, height := range []int{180, 360, 540} {
		b.Run(fmt.Sprint(height), func(b *testing.B) {
			size := 0
			for b.Loop() {
				data, err := thumbs.sixel(b.Context(), v, height*16/9, height)
				if err != nil {
					b.Fatal(err)
				}
				size = len(data)
			}
			b.ReportMetric(float64(size)/1024, "KB/image")
		})
	}
}
