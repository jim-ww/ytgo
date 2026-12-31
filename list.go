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
	error string // the same, if loading them failed

	all      []video
	visible  []video // the part of all that matches filter
	filter   string
	selected int             // index into visible
	offset   int             // first visible row
	marked   map[string]bool // by ID, may have some that are gone
	hidden   map[string]bool // by ID, not to be added
	source   int             // changes with each reset
	mix      string          // ID of the mix it shows, if it does

	// fetch loads the page after token. It is nil for lists that are complete.
	fetch    func(ctx context.Context, token string) (page, error)
	next     string
	seek     string // ID of the video to select once the first page is there
	ytdlp    bool   // the videos are from yt-dlp, as YouTube did not work
	loading  bool
	failed   bool               // to load the next page
	progress string             // of loading, if known
	cancel   context.CancelFunc // aborts the running fetch, if loading

	completed func() // called once all pages are loaded, see complete
}

// reset empties the list and makes fetch the source of its videos.
func (l *list) reset(fetch func(context.Context, string) (page, error)) {
	l.abort()
	l.fetch, l.next, l.seek, l.failed, l.ytdlp = fetch, "", "", false, false
	l.selected, l.offset = 0, 0
	l.marked, l.hidden, l.mix = nil, nil, ""
	l.source++
	l.setVideos(nil)
}

func (l *list) abort() {
	l.completed = nil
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

// replaceVideos is setVideos with the selection staying on its video. If that is
// gone, it goes to the closest one after it that is still there, or else before.
func (l *list) replaceVideos(videos []video) {
	old, selected := l.visible, l.selected
	l.setVideos(videos)
	index := make(map[string]int, len(l.visible))
	for i, v := range l.visible {
		index[v.ID] = i
	}
	for _, v := range old[min(selected, len(old)):] {
		if i, ok := index[v.ID]; ok {
			l.moveTo(i)
			return
		}
	}
	for i := selected - 1; i >= 0; i-- {
		if j, ok := index[old[i].ID]; ok {
			l.moveTo(j)
			return
		}
	}
}

// refreshVideos is replaceVideos, but the selection stays at the top if it is
// there, to show what is new.
func (l *list) refreshVideos(videos []video) {
	if l.selected == 0 {
		l.setVideos(videos)
	} else {
		l.replaceVideos(videos)
	}
}

// selectID selects the video with the given ID, if it is shown.
func (l *list) selectID(id string) {
	if i := slices.IndexFunc(l.visible, func(v video) bool { return v.ID == id }); i >= 0 {
		l.moveTo(i)
	}
}

// appendPage adds the videos of p that are not listed yet.
func (l *list) appendPage(p page) {
	l.all = appendNew(l.all, without(p.videos, l.hidden))
	l.next, l.ytdlp = p.next, l.ytdlp || p.ytdlp
	if p.next == "" {
		l.fetch = nil
	}
	l.applyFilter()
	l.selectID(l.seek)
	l.seek = ""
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
