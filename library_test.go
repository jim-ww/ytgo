package main

import (
	"path/filepath"
	"testing"
)

func ids(videos []video) string {
	s := ""
	for _, v := range videos {
		s += v.ID
	}
	return s
}

func TestLibrary(t *testing.T) {
	path := filepath.Join(t.TempDir(), "new", "data.json")
	first, err := openLibrary(path)
	if err != nil {
		t.Fatal(err)
	}
	second, err := openLibrary(path)
	if err != nil {
		t.Fatal(err)
	}

	// Two instances take turns writing the same file.
	for _, err := range []error{
		first.addHistory(video{ID: "a"}),
		second.addHistory(video{ID: "b"}),
		first.addHistory(video{ID: "c"}),
		second.addHistory(video{ID: "a"}),
		first.setWatchLater(video{ID: "d"}, true),
		first.removeHistory("b"),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}

	got, err := openLibrary(path)
	if err != nil {
		t.Fatal(err)
	}
	if ids(got.History) != "ac" {
		t.Errorf("history = %q, want %q", ids(got.History), "ac")
	}
	if !got.isSaved("d") || got.isSaved("a") {
		t.Errorf("watch later = %q, want %q", ids(got.WatchLater), "d")
	}
}

func TestPlaylists(t *testing.T) {
	lib, err := openLibrary(filepath.Join(t.TempDir(), "data.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, err := range []error{
		lib.addToPlaylist("mix", video{ID: "a"}),
		lib.addToPlaylist("mix", video{ID: "b"}),
		lib.addToPlaylist("mix", video{ID: "a"}),
		lib.addToPlaylist(watchLaterName, video{ID: "c"}),
		lib.createPlaylist("other"),
		lib.createPlaylist("mix"), // keeps the existing one
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	if got := ids(*lib.playlist("mix")); got != "ab" {
		t.Errorf("mix = %q, want %q", got, "ab")
	}
	if !lib.isSaved("c") || len(lib.Playlists) != 2 {
		t.Errorf("playlists = %+v, watch later = %+v", lib.Playlists, lib.WatchLater)
	}

	for _, taken := range []string{"other", watchLaterName} {
		if err := lib.renamePlaylist("mix", taken); err == nil {
			t.Errorf("renamed to the existing name %q", taken)
		}
	}
	if err := lib.renamePlaylist("mix", "songs"); err != nil {
		t.Fatal(err)
	}
	if err := lib.deletePlaylist("other"); err != nil {
		t.Fatal(err)
	}
	if lib.playlist("mix") != nil || lib.playlist("other") != nil || ids(*lib.playlist("songs")) != "ab" {
		t.Errorf("playlists = %+v, want only songs", lib.Playlists)
	}
}
