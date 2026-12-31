package main

import (
	"context"
	"slices"
	"strings"
)

// list is a scrollable list of videos shown in its own tab.
type list struct {
	name  string
	input input
	empty string // shown when there are no videos

	all      []video
	visible  []video // the part of all that matches filter
	filter   string
	selected int // index into visible
	offset   int // first visible row

	// fetch loads the page after token. It is nil for lists that are complete.
	fetch    func(ctx context.Context, token string) (page, error)
	next     string
	loading  bool
	progress string             // of loading, if known
	cancel   context.CancelFunc // aborts the running fetch, if loading
}

// reset empties the list and makes fetch the source of its videos.
func (l *list) reset(fetch func(context.Context, string) (page, error)) {
	l.abort()
	l.fetch, l.next = fetch, ""
	l.selected, l.offset = 0, 0
	l.setVideos(nil)
}

func (l *list) abort() {
	if l.loading {
		l.cancel()
		l.loading = false
		l.progress = ""
	}
}

func (l *list) setVideos(videos []video) {
	l.all = videos
	l.applyFilter()
}

// appendPage adds the videos of p that are not listed yet.
func (l *list) appendPage(p page) {
	seen := make(map[string]bool, len(l.all))
	for _, v := range l.all {
		seen[v.ID] = true
	}
	for _, v := range p.videos {
		if !seen[v.ID] {
			seen[v.ID] = true
			l.all = append(l.all, v)
		}
	}
	l.next = p.next
	if p.next == "" {
		l.fetch = nil
	}
	l.applyFilter()
}

func (l *list) setFilter(filter string) {
	l.filter = filter
	l.selected, l.offset = 0, 0
	l.applyFilter()
}

func (l *list) applyFilter() {
	words := strings.Fields(strings.ToLower(l.filter))
	l.visible = nil
	for _, v := range l.all {
		text := strings.ToLower(v.Title + " " + v.Channel)
		if !slices.ContainsFunc(words, func(w string) bool { return !strings.Contains(text, w) }) {
			l.visible = append(l.visible, v)
		}
	}
	l.moveTo(l.selected)
}

func (l *list) moveTo(i int) {
	l.selected = max(0, min(i, len(l.visible)-1))
}

// scroll adjusts the offset so that the selection is within the given number
// of rows.
func (l *list) scroll(rows int) {
	l.offset = min(l.offset, l.selected, max(0, len(l.visible)-rows))
	l.offset = max(l.offset, l.selected-rows+1)
}

func (l *list) current() (video, bool) {
	if len(l.visible) == 0 {
		return video{}, false
	}
	return l.visible[l.selected], true
}
