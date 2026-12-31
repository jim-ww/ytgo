package main

import (
	"testing"
	"time"
)

func TestSortVideos(t *testing.T) {
	day := func(n int) time.Time { return time.Date(2026, 1, n, 0, 0, 0, 0, time.UTC) }
	const stored = "uabcd"
	for order, want := range map[string]string{
		"":         stored,
		"nonsense": stored,
		"newest":   "bcdau",
		"oldest":   "adcbu",
		"views":    "cdabu",
		"longest":  "dabcu",
		"shortest": "badcu",
		"channel":  "cdabu",
	} {
		videos := []video{
			{ID: "u", Duration: "LIVE"}, // nothing known
			{ID: "a", Channel: "x", Views: "1,000 views", Duration: "10:00", PublishedAt: day(1)},
			{ID: "b", Channel: "Y", Views: "999 views", Duration: "9:59", PublishedAt: day(4)},
			{ID: "c", Channel: "X", Views: "1.2M views", PublishedAt: day(3)},
			{ID: "d", Channel: "X", Views: "20K views", Duration: "1:00:00", PublishedAt: day(2)},
		}
		sortVideos(videos, order)
		if got := ids(videos); got != want {
			t.Errorf("%q: got %q, want %q", order, got, want)
		}
	}
	for _, id := range feedOrders {
		if orderName(id) == orderName("") {
			t.Errorf("%s is not among the orders", id)
		}
	}
}

func BenchmarkSortHistory(b *testing.B) {
	videos := make([]video, 10000)
	for i := range videos {
		videos[i] = testVideo(i)
		videos[i].Duration = formatDuration(int64(i*7919%10000 + 1))
	}
	for b.Loop() {
		inOrder(videos, "longest")
	}
}
