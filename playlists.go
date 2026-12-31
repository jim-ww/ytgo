package main

import (
	"cmp"
	"fmt"
	"slices"
)

const newPlaylistName = "+ New playlist"

// showPlaylists lists the playlists, and the videos of the open one. Each
// playlist is listed as a video with its name as the title, and the ID of its
// first video for the thumbnail.
func (a *app) showPlaylists() {
	var rows []video
	add := func(name string, videos []video) {
		row := video{Title: name, Duration: countVideos(len(videos))}
		if len(videos) > 0 {
			row.ID, row.Thumbnail = videos[0].ID, videos[0].Thumbnail
		}
		rows = append(rows, row)
	}
	add(watchLaterName, a.library.WatchLater)
	for _, p := range a.library.Playlists {
		add(p.Name, p.Videos)
	}
	rows = append(rows, video{Title: newPlaylistName})

	selected, _ := a.playlists.current()
	name := cmp.Or(a.playlist.name, selected.Title)
	a.playlists.setVideos(rows)
	if i := slices.IndexFunc(a.playlists.visible, func(row video) bool { return row.Title == name }); i >= 0 {
		a.playlists.moveTo(i)
	}

	if a.playlist.name == "" {
		return
	}
	videos := a.library.playlist(a.playlist.name)
	if videos == nil { // deleted, maybe by another instance
		a.closePlaylist()
		return
	}
	a.playlist.refreshVideos(inOrder(*videos, *a.library.playlistOrder(a.playlist.name)))
}

func countVideos(n int) string {
	switch n {
	case 0:
		return "empty"
	case 1:
		return "1 video"
	}
	return fmt.Sprintf("%d videos", n)
}

// selectedPlaylist returns the name of the open playlist or, in the list of
// them, of the selected one. It is empty if there is none.
func (a *app) selectedPlaylist() string {
	switch a.tab {
	case a.playlist:
		return a.playlist.name
	case a.playlists:
		if row, ok := a.playlists.current(); ok && a.library.playlist(row.Title) != nil {
			return row.Title
		}
	}
	return ""
}

// openPlaylist opens the selected playlist, or creates one.
func (a *app) openPlaylist() {
	if name := a.selectedPlaylist(); name != "" {
		a.enterPlaylist(name)
	} else if len(a.playlists.visible) > 0 {
		a.newPlaylist()
	}
}

func (a *app) enterPlaylist(name string) {
	a.playlist.name = name
	a.playlist.empty = "This playlist is empty, press p on a video to add it"
	if name == watchLaterName {
		a.playlist.empty = "Nothing saved yet, press w on a video to add it"
	}
	a.playlist.input.set("")
	a.playlist.setFilter("")
	a.refreshLibrary()
	a.openTab(a.playlist)
}

// closePlaylist goes back to the list of playlists.
func (a *app) closePlaylist() {
	a.playlist.name = ""
	if a.tab == a.playlist {
		a.openTab(a.playlists)
	}
}

func (a *app) newPlaylist() {
	a.picker = newPicker("Name of the new playlist", nil)
	a.picker.createLabel = "Create "
	a.picker.create = func(name string) {
		if a.report(a.library.createPlaylist(name)) {
			a.enterPlaylist(name)
		}
	}
}

// changeablePlaylist is like selectedPlaylist, without the one that always
// stays.
func (a *app) changeablePlaylist() string {
	if name := a.selectedPlaylist(); name != watchLaterName {
		return name
	}
	return ""
}

func (a *app) renamePlaylist() {
	name := a.changeablePlaylist()
	a.picker = newPicker("New name", nil)
	a.picker.createLabel = "Rename to: "
	a.picker.create = func(newName string) {
		if !a.report(a.library.renamePlaylist(name, newName)) {
			return
		}
		if a.playlist.name == name {
			a.playlist.name = newName
		}
		a.refreshLibrary()
	}
	a.picker.input.set(name)
	a.picker.filter()
}

func (a *app) deletePlaylist() {
	name := a.changeablePlaylist()
	a.picker = newPicker("Delete "+name+"?", []choice{
		{"Keep " + name, "", func() {}},
		{"Delete " + name, "(" + countVideos(len(*a.library.playlist(name))) + ")", func() {
			if a.report(a.library.deletePlaylist(name)) {
				a.status = "Deleted " + name
			}
			a.refreshLibrary()
		}},
	})
}
