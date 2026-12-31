package main

import (
	"errors"
	"path/filepath"
	"sync"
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

func TestLibraryInstances(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data.json")
	const instances, videos = 4, 10
	var wg sync.WaitGroup
	for i := range instances {
		wg.Go(func() {
			lib, err := openLibrary(path)
			for j := range videos {
				err = errors.Join(err, lib.addHistory(testVideo(i*videos+j)))
			}
			if err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	lib, err := openLibrary(path)
	if err != nil {
		t.Fatal(err)
	}
	if n := len(lib.History); n != instances*videos {
		t.Errorf("history has %d videos, want %d", n, instances*videos)
	}
}

func BenchmarkAddHistory(b *testing.B) {
	lib := &library{path: filepath.Join(b.TempDir(), "data.json")}
	for i := range 10000 {
		v := testVideo(i)
		v.Title += " with a title of an ordinary length"
		v.Thumbnail = "https://i.ytimg.com/vi/00000000000/hq720.jpg?sqp=-oaymwEXCNAFEJQDSFryq4qpAwkIARUAAIhCGAE="
		lib.History = append(lib.History, v)
	}
	if err := lib.update(func() {}); err != nil {
		b.Fatal(err)
	}
	for b.Loop() {
		if err := lib.addHistory(testVideo(1)); err != nil {
			b.Fatal(err)
		}
	}
}
