package main

import (
	"cmp"
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// maxFeedVideos is how many videos YouTube lists in the feed of a channel.
const maxFeedVideos = 15

// feedOrders are the ways to sort the subscription feed.
var feedOrders = []string{"newest", "views", "channel"}

var feedSortNames = map[string]string{
	"newest":  "newest first",
	"views":   "most viewed first",
	"channel": "by channel",
}

func sortFeed(videos []video, order string) {
	slices.SortStableFunc(videos, func(a, b video) int {
		newest := b.PublishedAt.Compare(a.PublishedAt)
		switch order {
		case "views":
			return cmp.Or(cmp.Compare(viewCount(b), viewCount(a)), newest)
		case "channel":
			return cmp.Or(strings.Compare(strings.ToLower(a.Channel), strings.ToLower(b.Channel)), newest)
		default:
			return newest
		}
	})
}

// feed loads the latest videos of all channels, at most limit of each. It calls
// result for each channel as it arrives, from any goroutine, and returns after
// the last one.
func (y *youtube) feed(ctx context.Context, channels []channel, limit int, result func(channel, []video, error)) {
	var wg sync.WaitGroup
	slots := make(chan struct{}, 24)
	for _, ch := range channels {
		slots <- struct{}{}
		wg.Go(func() {
			defer func() { <-slots }()
			videos, err := y.latest(ctx, ch.ID)
			result(ch, videos[:min(len(videos), limit)], err)
		})
	}
	wg.Wait()
}

// The feed is kept next to the library, to have something to show until it is
// loaded again.
func feedCachePath(dataPath string) string { return filepath.Join(filepath.Dir(dataPath), "feed.json") }

// loadFeedCache returns the feed as it was last saved, or nothing if there is
// none to use.
func loadFeedCache(dataPath string) []video {
	var p page
	var videos []video
	data, err := os.ReadFile(feedCachePath(dataPath))
	if err != nil || json.Unmarshal(data, &videos) != nil {
		return nil
	}
	for _, v := range videos {
		p.addVideo(v)
	}
	return p.videos
}

func saveFeedCache(dataPath string, videos []video) error {
	data, err := json.Marshal(videos)
	if err != nil {
		return err
	}
	return writeFile(feedCachePath(dataPath), data)
}

var (
	errNotFound    = errors.New("youtube: not found")
	errUnavailable = errors.New("youtube")
)

// latest returns the most recent videos of a channel, newest first. Unlike
// channelVideos it is cheap and knows exact dates, but not the duration.
func (y *youtube) latest(ctx context.Context, channelID string) ([]video, error) {
	// This playlist holds the uploads without shorts. It does not exist for
	// channels that have nothing else.
	videos, err := y.rss(ctx, "playlist_id=UULF"+strings.TrimPrefix(channelID, "UC"), true)
	switch {
	case errors.Is(err, errNotFound):
		return y.rss(ctx, "channel_id="+channelID, true)
	case errors.Is(err, errUnavailable):
		// The feed of the channel often still works, if not at once.
		videos, err = y.rss(ctx, "channel_id="+channelID, false)
		if errors.Is(err, errUnavailable) {
			videos, err = y.rss(ctx, "channel_id="+channelID, false)
		}
	}
	return videos, err
}

func (y *youtube) rss(ctx context.Context, query string, shorts bool) ([]video, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, y.baseURL+"/feeds/videos.xml?"+query, nil)
	if err != nil {
		return nil, err
	}
	resp, err := y.do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	var feed struct {
		Entries []struct {
			ID        string `xml:"videoId"`
			ChannelID string `xml:"channelId"`
			Title     string `xml:"title"`
			Link      struct {
				URL string `xml:"href,attr"`
			} `xml:"link"`
			Author     string    `xml:"author>name"`
			Published  time.Time `xml:"published"`
			Statistics struct {
				Views int64 `xml:"views,attr"`
			} `xml:"group>community>statistics"`
		} `xml:"entry"`
	}
	if err := xml.NewDecoder(resp.Body).Decode(&feed); err != nil {
		return nil, fmt.Errorf("youtube: decode feed: %w", err)
	}
	var p page
	for _, e := range feed.Entries {
		if !shorts && strings.Contains(e.Link.URL, "/shorts/") {
			continue
		}
		p.addVideo(video{
			ID: e.ID, Title: e.Title, Channel: e.Author, ChannelID: e.ChannelID,
			Views: formatViews(e.Statistics.Views), PublishedAt: e.Published,
		})
	}
	return p.videos, nil
}

// formatViews renders n like "1,234,567 views", or as nothing if unknown.
func formatViews(n int64) string {
	if n <= 0 {
		return ""
	}
	s := strconv.FormatInt(n, 10)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s + " views"
}

// viewCount is the inverse of formatViews.
func viewCount(v video) int64 {
	digits, _, _ := strings.Cut(v.Views, " ")
	n, _ := strconv.ParseInt(strings.ReplaceAll(digits, ",", ""), 10, 64)
	return n
}

// ago renders the time passed since t in its largest unit.
func ago(t, now time.Time) string {
	const day = 24 * time.Hour
	d := now.Sub(t)
	for _, unit := range []struct {
		name string
		size time.Duration
	}{
		{"year", 365 * day}, {"month", 30 * day}, {"week", 7 * day},
		{"day", day}, {"hour", time.Hour}, {"minute", time.Minute},
	} {
		if n := int(d / unit.size); n == 1 {
			return "1 " + unit.name + " ago"
		} else if n > 1 {
			return fmt.Sprintf("%d %ss ago", n, unit.name)
		}
	}
	return "just now"
}
