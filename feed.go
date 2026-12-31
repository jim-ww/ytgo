package main

import (
	"cmp"
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"hash/fnv"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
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

const (
	// feedMaxAge is for how long YouTube itself caches a feed, so that asking
	// again earlier is of no use.
	feedMaxAge = 15 * time.Minute

	feedLoaders   = 8  // requests at the same time
	feedMaxErrors = 5  // in a row, before giving up on the feeds
	feedMaxPages  = 30 // to load instead of feeds, which are far smaller
)

// feedCache is the feed as it is kept on the disk.
type feedCache struct {
	Videos []video              `json:"videos"`
	Checks map[string]feedCheck `json:"checks"` // by channel ID
}

// feedCheck is the last attempt to load the feed of a channel.
type feedCheck struct {
	At     time.Time `json:"at"`
	Failed bool      `json:"failed,omitzero"`
}

// feedCachePath returns where to keep the feed of the library at dataPath. Every
// library has its own, as they differ in subscriptions.
func feedCachePath(dataPath string) string {
	if abs, err := filepath.Abs(dataPath); err == nil {
		dataPath = abs
	}
	hash := fnv.New32a()
	hash.Write([]byte(dataPath))
	return defaultCacheDir(fmt.Sprintf("feed-%08x.json", hash.Sum32()))
}

// loadFeedCache returns the feed as it was last saved, or an empty one if there
// is none to use.
func loadFeedCache(dataPath string) feedCache {
	var c feedCache
	data, err := os.ReadFile(feedCachePath(dataPath))
	if err != nil || json.Unmarshal(data, &c) != nil {
		c = feedCache{}
	}
	var p page
	for _, v := range c.Videos {
		p.addVideo(v)
	}
	c.Videos = p.videos
	if c.Checks == nil {
		c.Checks = make(map[string]feedCheck)
	}
	return c
}

func (c feedCache) save(dataPath string) error {
	data, err := json.Marshal(c)
	if err != nil {
		return err
	}
	return writeFile(feedCachePath(dataPath), data)
}

// due returns the channels to check again, the longest unchecked first. The
// longer a channel has had no new video, the less often it is due, unless the
// user asks for it.
func (c feedCache) due(channels []channel, now time.Time, asked bool) []channel {
	newest := make(map[string]time.Time)
	for _, v := range c.Videos {
		if v.PublishedAt.After(newest[v.ChannelID]) {
			newest[v.ChannelID] = v.PublishedAt
		}
	}
	var due []channel
	for _, ch := range channels {
		check, checked := c.Checks[ch.ID]
		interval := feedMaxAge
		switch {
		case asked && check.Failed:
			interval = 0
		case !asked && !check.Failed:
			interval = min(max(now.Sub(newest[ch.ID])/10, time.Hour), 24*time.Hour)
		}
		if !checked || now.Sub(check.At) >= interval {
			due = append(due, ch)
		}
	}
	slices.SortStableFunc(due, func(a, b channel) int { return c.Checks[a.ID].At.Compare(c.Checks[b.ID].At) })
	return due
}

// feed loads the latest videos of all channels, at most limit of each. It calls
// result for each channel as it arrives, from any goroutine, and returns after
// the last one.
func (y *youtube) feed(ctx context.Context, channels []channel, limit int, result func(channel, []video, error)) {
	var wg sync.WaitGroup
	slots := make(chan struct{}, feedLoaders)
	l := feedLoader{youtube: y, pages: feedMaxPages}
	for _, ch := range channels {
		slots <- struct{}{}
		wg.Go(func() {
			defer func() { <-slots }()
			videos, err := l.latest(ctx, ch)
			result(ch, videos[:min(len(videos), limit)], err)
		})
	}
	wg.Wait()
}

var (
	errNotFound    = errors.New("youtube: not found")
	errUnavailable = errors.New("youtube")
	errRateLimited = errors.New("youtube: too many requests, try again later")
)

// feedLoader loads the feeds of many channels. It learns from failures, to not
// repeat for every channel what does not work anyway.
type feedLoader struct {
	youtube *youtube

	mu       sync.Mutex
	noLong   bool  // the feeds without shorts are unavailable
	failures int   // of feeds in a row
	pages    int   // that may still be loaded instead
	stop     error // no more requests, if set
}

// latest returns the most recent videos of a channel, newest first.
func (l *feedLoader) latest(ctx context.Context, ch channel) ([]video, error) {
	l.mu.Lock()
	noLong, noFeeds, stop := l.noLong, l.failures >= feedMaxErrors, l.stop
	l.mu.Unlock()
	if stop != nil {
		return nil, stop
	}

	videos, err := []video(nil), errUnavailable
	if !noFeeds {
		videos, err = l.fromFeed(ctx, ch, noLong)
	}
	if errors.Is(err, errUnavailable) && l.takePage() {
		videos, err = l.fromPage(ctx, ch)
	}
	if errors.Is(err, errRateLimited) {
		l.mu.Lock()
		l.stop = err
		l.mu.Unlock()
	}
	return videos, err
}

// takePage returns whether another page may be loaded.
func (l *feedLoader) takePage() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.pages--
	return l.pages >= 0
}

// fromFeed loads the RSS feed of a channel. Compared to its page this is small,
// does not count towards the limits on requests, and has exact dates, but no
// durations.
func (l *feedLoader) fromFeed(ctx context.Context, ch channel, noLong bool) ([]video, error) {
	if !noLong {
		// This playlist holds the uploads without shorts. It does not exist for
		// channels that have nothing else.
		videos, err := l.youtube.rss(ctx, "playlist_id=UULF"+strings.TrimPrefix(ch.ID, "UC"), true)
		switch {
		case errors.Is(err, errNotFound):
			return l.youtube.rss(ctx, "channel_id="+ch.ID, true)
		case !errors.Is(err, errUnavailable):
			return videos, err
		}
		l.mu.Lock()
		l.noLong = true
		l.mu.Unlock()
	}
	videos, err := l.youtube.rss(ctx, "channel_id="+ch.ID, false)
	l.mu.Lock()
	defer l.mu.Unlock()
	if errors.Is(err, errUnavailable) {
		l.failures++
	} else {
		l.failures = 0
	}
	return videos, err
}

// fromPage loads the page of a channel. It only tells roughly when a video was
// published.
func (l *feedLoader) fromPage(ctx context.Context, ch channel) ([]video, error) {
	p, err := l.youtube.channelPage(ctx, ch, "")
	return p.videos, err
}

// setDates turns relative dates of videos into rough ones, which stay true. They
// were found when they were watched last, or else now.
func setDates(videos []video, now time.Time) {
	for i := range videos {
		v := &videos[i]
		if !v.PublishedAt.IsZero() || v.Published == "" {
			continue
		}
		found := now
		if !v.WatchedAt.IsZero() {
			found = v.WatchedAt
		}
		v.PublishedAt = parseAgo(v.Published, found).UTC().Truncate(time.Second)
	}
}

// keepDates replaces rough dates of videos by those already known.
func keepDates(videos, known []video) {
	dates := make(map[string]time.Time, len(known))
	for _, v := range known {
		dates[v.ID] = v.PublishedAt
	}
	for i, v := range videos {
		if date, ok := dates[v.ID]; ok && v.Published != "" { // from a page
			videos[i].PublishedAt = date
		}
	}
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

var agoPattern = regexp.MustCompile(`(\d+) ?(mo|[smhdwy])[a-z]* ago`)

// parseAgo is roughly the inverse of ago. It also understands "2y ago", and
// returns the zero time for anything else.
func parseAgo(s string, now time.Time) time.Time {
	const day = 24 * time.Hour
	m := agoPattern.FindStringSubmatch(s)
	if m == nil {
		return time.Time{}
	}
	n, err := strconv.Atoi(m[1])
	if err != nil || n > 1000 {
		return time.Time{}
	}
	unit := map[string]time.Duration{
		"s": time.Second, "m": time.Minute, "h": time.Hour,
		"d": day, "w": 7 * day, "mo": 30 * day, "y": 365 * day,
	}[m[2]]
	return now.Add(-time.Duration(n) * unit)
}
