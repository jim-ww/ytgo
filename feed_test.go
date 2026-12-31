package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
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

// During an outage of the feeds, the number of requests must stay small.
func TestFeedUnavailable(t *testing.T) {
	const id = "aaaaaaaaaaa"
	tests := []struct {
		name          string
		feed, page    int // status
		channels      int
		loaded, limit int // limit on requests
	}{
		{"only the feeds without shorts", http.StatusOK, http.StatusOK, 100, 100, 100 + feedLoaders},
		{"all feeds", http.StatusServiceUnavailable, http.StatusOK, 100, feedMaxPages, feedMaxPages + feedMaxErrors + 2*feedLoaders},
		{"rate limit", http.StatusTooManyRequests, http.StatusTooManyRequests, 100, 0, 2 * feedLoaders},
	}
	for _, tt := range tests {
		var requests, loaded atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			requests.Add(1)
			switch {
			case r.Method == http.MethodPost:
				w.WriteHeader(tt.page)
				fmt.Fprint(w, strings.Replace(channelResponse, "onResponseReceivedActions", "contents\":{\"twoColumnBrowseResultsRenderer\":{\"tabs\":[{}]}},\"onResponseReceivedActions", 1))
			case r.URL.Query().Has("playlist_id"):
				w.WriteHeader(http.StatusServiceUnavailable)
			default:
				w.WriteHeader(tt.feed)
				fmt.Fprintf(w, `<feed xmlns:yt="a">
					<entry><yt:videoId>sssssssssss</yt:videoId><link rel="alternate" href="https://www.youtube.com/shorts/sssssssssss"/><published>2026-12-22T20:12:56+00:00</published></entry>
					<entry><yt:videoId>%s</yt:videoId><link rel="alternate" href="https://www.youtube.com/watch?v=%[1]s"/><published>2026-12-22T20:12:56+00:00</published></entry>
					</feed>`, id)
			}
		}))
		var channels []channel
		for i := range tt.channels {
			channels = append(channels, channel{ID: fmt.Sprintf("UC%d", i)})
		}
		(&youtube{baseURL: srv.URL, client: srv.Client()}).feed(t.Context(), channels, 15, func(_ channel, videos []video, err error) {
			if err != nil {
				return
			}
			loaded.Add(1)
			if len(videos) != 1 || videos[0].ID == "sssssssssss" || videos[0].PublishedAt.IsZero() {
				t.Errorf("%s: got %+v", tt.name, videos)
			}
		})
		srv.Close()
		if n := int(loaded.Load()); n != tt.loaded {
			t.Errorf("%s: loaded %d channels, want %d", tt.name, n, tt.loaded)
		}
		if n := int(requests.Load()); n > tt.limit {
			t.Errorf("%s: %d requests, want at most %d", tt.name, n, tt.limit)
		}
	}
}

func TestFeedDue(t *testing.T) {
	now := time.Now()
	ago := func(d time.Duration) time.Time { return now.Add(-d) }
	const day = 24 * time.Hour
	c := feedCache{
		Videos: []video{
			{ChannelID: "active", PublishedAt: ago(2 * time.Hour)},
			{ChannelID: "weekly", PublishedAt: ago(5 * day)}, // every 12 hours
			{ChannelID: "dead", PublishedAt: ago(1000 * day)},
		},
		Checks: map[string]feedCheck{},
	}
	channels := []channel{{ID: "active"}, {ID: "weekly"}, {ID: "dead"}}
	tests := []struct {
		since         time.Duration
		failed, asked bool
		want          string
	}{
		{10 * time.Minute, false, false, ""},
		{10 * time.Minute, false, true, ""},
		{20 * time.Minute, false, false, ""},
		{20 * time.Minute, false, true, "active weekly dead"},
		{2 * time.Hour, false, false, "active"},
		{13 * time.Hour, false, false, "active weekly"},
		{25 * time.Hour, false, false, "active weekly dead"},
		{time.Minute, true, false, ""},
		{time.Minute, true, true, "active weekly dead"},
		{20 * time.Minute, true, false, "active weekly dead"},
	}
	for _, tt := range tests {
		for _, ch := range channels {
			c.Checks[ch.ID] = feedCheck{At: ago(tt.since), Failed: tt.failed}
		}
		var got []string
		for _, ch := range c.due(channels, now, tt.asked) {
			got = append(got, ch.ID)
		}
		if strings.Join(got, " ") != tt.want {
			t.Errorf("after %v, failed %v, asked %v: due are %v, want %s", tt.since, tt.failed, tt.asked, got, tt.want)
		}
	}
	if due := c.due([]channel{{ID: "active"}, {ID: "new"}}, now, false); len(due) != 2 || due[0].ID != "new" {
		t.Errorf("due are %v, want the new channel first", due)
	}
}

func TestParseAgo(t *testing.T) {
	now := time.Now()
	const day = 24 * time.Hour
	for s, want := range map[string]time.Duration{
		"8 days ago": 8 * day, "1 month ago": 30 * day, "2mo ago": 60 * day, "5 minutes ago": 5 * time.Minute,
		"2y ago": 730 * day, "Streamed 3 weeks ago": 21 * day, "1 hour ago": time.Hour,
	} {
		if got := now.Sub(parseAgo(s, now)); got != want {
			t.Errorf("%s is %v, want %v", s, got, want)
		}
	}
	if got := parseAgo("Premieres tomorrow", now); !got.IsZero() {
		t.Errorf("got %v for no age", got)
	}
}

func TestFeedCachePath(t *testing.T) {
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	t.Chdir(t.TempDir())
	abs, err := filepath.Abs("a.json")
	if err != nil {
		t.Fatal(err)
	}
	if feedCachePath("a.json") != feedCachePath(abs) {
		t.Error("the same library has two caches")
	}
	if feedCachePath("a.json") == feedCachePath("b.json") {
		t.Error("two libraries share a cache")
	}
}
