package main

import (
	"context"
	"fmt"
	"slices"
)

// maxPlaylist is how many videos to load of a playlist at most, which is also
// how many YouTube allows.
const maxPlaylist = 5000

// openOnline opens a playlist of YouTube at the given video, if any. The name is
// shown until the real one is known.
func (a *app) openOnline(id, name, videoID string) {
	l := a.online
	if a.tab != l {
		a.beforeOnline = a.tab
	}
	l.name, l.empty = name, "This playlist is empty"
	l.error = "This playlist cannot be loaded right now, press r to try again"
	l.input.set("")
	l.filter = ""
	a.setOnline(l, id)
	if l.mix != "" {
		l.error = "There is no mix to show, press r to try again"
	}
	l.seek = videoID
	a.openTab(l)
	a.loadMore(l)
}

// setOnline makes a playlist of YouTube the source of l.
func (a *app) setOnline(l *list, id string) {
	l.reset(func(ctx context.Context, token string) (page, error) {
		return a.youtube.playlistVideos(ctx, id, token)
	})
	if isMix(id) {
		l.mix = id
	}
}

// closeOnline goes back to where the playlist was opened from, if that is still
// there.
func (a *app) closeOnline() {
	a.online.abort()
	a.online.name = ""
	l := a.beforeOnline
	if l != a.playlists && l != a.playlist && !slices.Contains(a.tabs(), l) {
		l = a.search
	}
	a.openTab(l)
}

// selectedOnline returns the open playlist of YouTube, or the one selected among
// the search results along with its name. It is nil if there is none.
func (a *app) selectedOnline() (l *list, name string) {
	if a.tab == a.online {
		return a.online, a.online.name
	}
	if v, ok := a.tab.current(); ok && v.kind == kindPlaylist {
		l := &list{}
		a.setOnline(l, v.ID)
		return l, v.Title
	}
	return nil, ""
}

// copyOnline makes a local playlist out of the selected one of YouTube.
func (a *app) copyOnline() {
	l, name := a.selectedOnline()
	a.picker = newPicker("Name of the copy", nil)
	a.picker.createLabel = "Copy to new playlist: "
	a.picker.create = func(name string) {
		if a.library.playlist(name) != nil {
			a.report(errPlaylistExists(name))
			return
		}
		a.status = "Copying to " + name + "…"
		a.complete(l, func() {
			if a.report(a.library.newPlaylist(name, l.all)) {
				a.status = "Copied " + countVideos(len(l.all)) + " to " + name
			}
			a.refreshLibrary()
		})
	}
	a.picker.input.set(a.unusedPlaylistName(name))
	a.picker.filter()
}

func (a *app) unusedPlaylistName(name string) string {
	unused := name
	for i := 2; a.library.playlist(unused) != nil; i++ {
		unused = fmt.Sprintf("%s (%d)", name, i)
	}
	return unused
}

// complete loads all remaining pages of l before it calls done. Of a mix, which
// has no end, it only makes sure that there are some videos. It does not if
// that fails, or l is reset before.
func (a *app) complete(l *list, done func()) {
	if l.fetch == nil || l.mix != "" && len(l.all) > 0 {
		done()
		return
	}
	l.completed = done
	a.loadMore(l)
}

// continueLoading goes on with what complete started, after a page that added
// some videos, or none.
func (a *app) continueLoading(l *list, added int) {
	done := l.completed
	switch {
	case done == nil:
	case l.fetch == nil || l.mix != "" || added == 0 || len(l.all) >= maxPlaylist:
		l.completed = nil
		done()
	default:
		a.loadMore(l)
	}
}
