package main

import "slices"

// placed is a video along with its index in a list.
type placed struct {
	index int
	video video
}

// find returns those videos that have one of the given IDs.
func find(videos []video, ids map[string]bool) []placed {
	var found []placed
	for i, v := range videos {
		if ids[v.ID] {
			found = append(found, placed{i, v})
		}
	}
	return found
}

// putBack is the inverse of removing what find returned. It moves those that
// have been added again.
func putBack(videos []video, removed []placed) []video {
	ids := make(map[string]bool)
	for _, p := range removed {
		ids[p.video.ID] = true
	}
	videos = without(videos, ids)
	for _, p := range removed {
		videos = slices.Insert(videos, min(p.index, len(videos)), p.video)
	}
	return videos
}

func idSet(videos []video) map[string]bool {
	ids := make(map[string]bool, len(videos))
	for _, v := range videos {
		ids[v.ID] = true
	}
	return ids
}

// markedVideos returns the marked ones, also if the filter hides them.
func (l *list) markedVideos() []video {
	if len(l.marked) == 0 {
		return nil
	}
	var videos []video
	for _, p := range find(l.all, l.marked) {
		videos = append(videos, p.video)
	}
	return videos
}

// targets returns the videos that a key is for: the marked ones or, without
// any, the selected one.
func (a *app) targets() []video {
	if marked := a.tab.markedVideos(); len(marked) > 0 {
		return marked
	}
	if v, ok := a.tab.current(); ok {
		return []video{v}
	}
	return nil
}

// toggleMark marks the selected video, or no longer, and goes to the next one.
func (a *app) toggleMark() {
	v, ok := a.tab.current()
	if !ok {
		return
	}
	if a.tab.marked[v.ID] {
		delete(a.tab.marked, v.ID)
	} else {
		if a.tab.marked == nil {
			a.tab.marked = make(map[string]bool)
		}
		a.tab.marked[v.ID] = true
	}
	a.moveTo(a.tab.selected + 1)
}

// toggleAllMarks marks all videos that are shown, or none if some are marked.
func (a *app) toggleAllMarks() {
	if len(a.tab.markedVideos()) > 0 {
		a.tab.marked = nil
	} else {
		a.tab.marked = idSet(onlyVideos(a.tab.visible))
	}
}

// some describes videos to the user as an object, like "3 videos". A single one
// goes without saying.
func some(videos []video) string {
	if len(videos) == 1 {
		return ""
	}
	return " " + countVideos(len(videos))
}

func containsAll(videos, wanted []video) bool {
	ids := idSet(videos)
	return !slices.ContainsFunc(wanted, func(v video) bool { return !ids[v.ID] })
}

func (a *app) toggleWatchLater() {
	videos := a.targets()
	if containsAll(a.library.WatchLater, videos) {
		a.removeFrom(watchLaterName, videos)
		return
	}
	videos = without(videos, idSet(a.library.WatchLater))
	if a.report(a.library.addToPlaylist(watchLaterName, videos...)) {
		a.status = "Saved" + some(videos) + " to watch later"
		a.tab.marked = nil
	}
	a.refreshLibrary()
}

// remove takes the targets out of the history, the queue or the open playlist. In
// one of YouTube, that only hides them.
func (a *app) remove() {
	videos := a.targets()
	switch a.tab {
	case a.online:
		a.hideOnline(videos)
	case a.queue:
		if len(videos) > 0 {
			a.removeFromQueue(videos)
		}
	case a.history:
		if a.report(a.library.removeHistory(videos...)) {
			a.tab.marked = nil
			a.removed("Removed"+some(videos)+" from history", func() error { return a.library.restoreHistory(videos...) })
		}
		a.refreshLibrary()
	default:
		a.removeFrom(a.playlist.name, videos)
	}
}

func (a *app) removeFrom(playlist string, videos []video) {
	removed := find(*a.library.playlist(playlist), idSet(videos))
	if len(removed) == 0 {
		return
	}
	if a.report(a.library.removeFromPlaylist(playlist, videos...)) {
		a.tab.marked = nil
		a.removed("Removed"+some(videos)+" from "+playlist, func() error { return a.library.restoreToPlaylist(playlist, removed) })
	}
	a.refreshLibrary()
}

func (a *app) hideOnline(videos []video) {
	l := a.online
	ids := idSet(videos)
	removed, source := find(l.all, ids), l.source
	if l.hidden == nil {
		l.hidden = make(map[string]bool)
	}
	for id := range ids {
		l.hidden[id] = true
	}
	l.marked = nil
	l.replaceVideos(without(l.all, ids))
	a.removed("Left out"+some(videos), func() error {
		if l.source == source { // still the same playlist
			for id := range ids {
				delete(l.hidden, id)
			}
			l.replaceVideos(putBack(l.all, removed))
		}
		return nil
	})
}
