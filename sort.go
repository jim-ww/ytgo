package main

import (
	"cmp"
	"math"
	"slices"
	"strconv"
	"strings"
)

// order is a way to sort videos. The empty one leaves them as they are stored.
type order struct{ id, name string }

var orders = []order{
	{"", "default order"},
	{"newest", "newest first"},
	{"oldest", "oldest first"},
	{"views", "most viewed first"},
	{"longest", "longest first"},
	{"shortest", "shortest first"},
	{"channel", "by channel"},
}

// feedOrders are those for the subscriptions. YouTube's
// feeds do not tell how long videos are.
var feedOrders = []string{"newest", "oldest", "views", "channel"}

func orderName(id string) string {
	for _, o := range orders {
		if o.id == id {
			return o.name
		}
	}
	return orders[0].name
}

// sortVideos sorts videos by the order with the given ID. Those that lack what
// it goes by come last, and newer ones come first among equals.
func sortVideos(videos []video, id string) {
	const unknown = math.MinInt64
	date := func(v video) int64 {
		if v.PublishedAt.IsZero() {
			return unknown
		}
		return v.PublishedAt.Unix()
	}
	negative := func(n int64) int64 {
		if n == unknown {
			return n
		}
		return -n
	}
	positive := func(n int64) int64 {
		if n <= 0 {
			return unknown
		}
		return n
	}

	var rank func(video) int64 // highest first
	switch id {
	case "newest":
		rank = date
	case "oldest":
		rank = func(v video) int64 { return negative(date(v)) }
	case "views":
		rank = func(v video) int64 { return positive(viewCount(v)) }
	case "longest":
		rank = func(v video) int64 { return positive(seconds(v)) }
	case "shortest":
		rank = func(v video) int64 { return negative(positive(seconds(v))) }
	case "channel":
		rank = func(v video) int64 {
			if v.Channel == "" {
				return unknown
			}
			return 0
		}
	default:
		return
	}

	type ranked struct {
		video
		rank, date int64
		channel    string
	}
	all := make([]ranked, len(videos))
	for i, v := range videos {
		all[i] = ranked{video: v, rank: rank(v), date: date(v)}
		if id == "channel" {
			all[i].channel = strings.ToLower(v.Channel)
		}
	}
	slices.SortStableFunc(all, func(a, b ranked) int {
		return cmp.Or(cmp.Compare(b.rank, a.rank), cmp.Compare(a.channel, b.channel), cmp.Compare(b.date, a.date))
	})
	for i := range all {
		videos[i] = all[i].video
	}
}

// viewCount understands "1,234 views" as well as "1.2M views". It returns 0 if
// the number is unknown.
func viewCount(v video) int64 {
	number, _, _ := strings.Cut(v.Views, " ")
	number = strings.ReplaceAll(number, ",", "")
	factor := 1.0
	if n := len(number); n > 0 {
		if f, ok := map[byte]float64{'K': 1e3, 'M': 1e6, 'B': 1e9}[number[n-1]]; ok {
			number, factor = number[:n-1], f
		}
	}
	n, err := strconv.ParseFloat(number, 64)
	if err != nil {
		return 0
	}
	return int64(math.Round(n * factor))
}

// seconds is the inverse of formatDuration. It returns 0 for live streams.
func seconds(v video) int64 {
	var total int64
	for _, part := range strings.Split(v.Duration, ":") {
		n, err := strconv.ParseInt(part, 10, 64)
		if err != nil {
			return 0
		}
		total = total*60 + n
	}
	return total
}

// currentOrder returns where the library stores the order of the current tab,
// or nil if that cannot be sorted.
func (a *app) currentOrder() *string {
	switch a.tab {
	case a.subscriptions:
		return &a.library.FeedOrder
	case a.history:
		return &a.library.HistoryOrder
	case a.playlist:
		return a.library.playlistOrder(a.playlist.name)
	}
	return nil
}

// feedOrder returns the order of the subscriptions.
func (a *app) feedOrder() string { return cmp.Or(a.library.FeedOrder, a.cfg.FeedSort) }

// pickOrder offers the orders for the current tab.
func (a *app) pickOrder() {
	inFeed := a.tab == a.subscriptions
	current := *a.currentOrder()
	if inFeed {
		current = a.feedOrder()
	}
	var choices []choice
	for _, o := range orders {
		if inFeed && !slices.Contains(feedOrders, o.id) {
			continue
		}
		detail := ""
		switch {
		case o.id == current:
			detail = "✓"
		case o.id == "" && a.tab == a.history:
			detail = "last watched first"
		case o.id == "":
			detail = "as added"
		}
		choices = append(choices, choice{o.name, detail, func() {
			// Reading the file anew may move what this points to.
			err := a.library.update(func() {
				if order := a.currentOrder(); order != nil {
					*order = o.id
				}
			})
			a.report(err)
			a.refreshLibrary()
			a.showFeed(a.feed)
			a.moveTo(0)
		}})
	}
	a.picker = newPicker("Sort", choices)
}

// inOrder returns a sorted copy of videos.
func inOrder(videos []video, id string) []video {
	if id == "" {
		return videos
	}
	videos = slices.Clone(videos)
	sortVideos(videos, id)
	return videos
}
