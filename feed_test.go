package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

const feedEntry = `<entry>
	<yt:videoId>%s</yt:videoId><yt:channelId>%s</yt:channelId>
	<title>Tips &amp; tricks</title><author><name>Go</name></author>
	<published>%s</published><updated>2026-12-31T00:00:00+00:00</updated>
	<media:group><media:title>Other</media:title>
	<media:community><media:statistics views="2819812"/></media:community></media:group>
</entry>`

func TestFeed(t *testing.T) {
	entry := func(id, channel, published string) string { return fmt.Sprintf(feedEntry, id, channel, published) }
	feeds := map[string]string{
		"playlist_id=UULFvideos": entry("aaaaaaaaaaa", "UCvideos", "2026-12-22T20:12:56+00:00") +
			entry("bbbbbbbbbbb", "UCvideos", "2026-12-20T20:12:56+00:00") +
			entry("ccccccccccc", "UCvideos", "2026-12-19T20:12:56+00:00"),
		"channel_id=UCshorts": entry("ddddddddddd", "UCshorts", "2026-12-21T20:12:56+00:00"),
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		feed, ok := feeds[r.URL.RawQuery]
		if !ok {
			http.NotFound(w, r)
			return
		}
		fmt.Fprintf(w, `<?xml version="1.0"?><feed xmlns:yt="http://www.youtube.com/xml/schemas/2015"
			xmlns:media="http://search.yahoo.com/mrss/" xmlns="http://www.w3.org/2005/Atom">%s</feed>`, feed)
	}))
	defer srv.Close()
	yt := &youtube{baseURL: srv.URL, client: srv.Client()}

	var (
		mu     sync.Mutex
		videos []video
		failed []string
	)
	channels := []channel{{ID: "UCvideos"}, {ID: "UCgone"}, {ID: "UCshorts"}}
	yt.feed(t.Context(), channels, 2, func(ch channel, latest []video, err error) {
		mu.Lock()
		defer mu.Unlock()
		videos = append(videos, latest...)
		if err != nil {
			failed = append(failed, ch.ID)
		}
	})
	if !slices.Equal(failed, []string{"UCgone"}) {
		t.Errorf("failed = %v, want only UCgone", failed)
	}
	sortFeed(videos, "newest")
	if got := ids(videos); got != "aaaaaaaaaaa"+"ddddddddddd"+"bbbbbbbbbbb" {
		t.Errorf("videos = %q", got)
	}
	want := video{
		ID: "aaaaaaaaaaa", Title: "Tips & tricks", Channel: "Go", ChannelID: "UCvideos",
		Views: "2,819,812 views", PublishedAt: videos[0].PublishedAt,
	}
	if videos[0] != want || !want.PublishedAt.Equal(time.Date(2026, 12, 22, 20, 12, 56, 0, time.UTC)) {
		t.Errorf("video = %+v, want %+v", videos[0], want)
	}
}

func TestSortFeed(t *testing.T) {
	day := func(n int) time.Time { return time.Date(2026, 1, n, 0, 0, 0, 0, time.UTC) }
	videos := []video{
		{ID: "a", Channel: "x", Views: "1,000 views", PublishedAt: day(1)},
		{ID: "b", Channel: "Y", Views: "999 views", PublishedAt: day(3)},
		{ID: "c", Channel: "X", Views: "20,000 views", PublishedAt: day(2)},
	}
	for order, want := range map[string]string{"newest": "bca", "views": "cab", "channel": "cab"} {
		sortFeed(videos, order)
		if got := ids(videos); got != want {
			t.Errorf("%s: got %q, want %q", order, got, want)
		}
	}
}

func TestAgo(t *testing.T) {
	now := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)
	for _, tt := range []struct {
		passed time.Duration
		want   string
	}{
		{-time.Hour, "just now"},
		{30 * time.Second, "just now"},
		{90 * time.Minute, "1 hour ago"},
		{47 * time.Hour, "1 day ago"},
		{13 * 24 * time.Hour, "1 week ago"},
		{800 * 24 * time.Hour, "2 years ago"},
	} {
		if got := ago(now.Add(-tt.passed), now); got != tt.want {
			t.Errorf("ago(%v) = %q, want %q", tt.passed, got, tt.want)
		}
	}
}

func TestFormatViews(t *testing.T) {
	for n, want := range map[int64]string{0: "", 7: "7 views", 1000: "1,000 views", 1234567: "1,234,567 views"} {
		got := formatViews(n)
		if got != want {
			t.Errorf("formatViews(%d) = %q, want %q", n, got, want)
		}
		if back := viewCount(video{Views: strings.TrimSpace(got)}); back != n {
			t.Errorf("viewCount(%q) = %d, want %d", got, back, n)
		}
	}
}

func TestFeedUnavailable(t *testing.T) {
	requests := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if requests++; requests < 3 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		fmt.Fprint(w, `<feed xmlns:yt="a">
			<entry><yt:videoId>aaaaaaaaaaa</yt:videoId><link rel="alternate" href="https://www.youtube.com/shorts/aaaaaaaaaaa"/><published>2026-12-22T20:12:56+00:00</published></entry>
			<entry><yt:videoId>bbbbbbbbbbb</yt:videoId><link rel="alternate" href="https://www.youtube.com/watch?v=bbbbbbbbbbb"/><published>2026-12-22T20:12:56+00:00</published></entry>
			</feed>`)
	}))
	defer srv.Close()
	videos, err := (&youtube{baseURL: srv.URL, client: srv.Client()}).latest(t.Context(), "UCvideos")
	if err != nil || ids(videos) != "bbbbbbbbbbb" {
		t.Errorf("got %v, %v, want only the video that is no short", videos, err)
	}
}
