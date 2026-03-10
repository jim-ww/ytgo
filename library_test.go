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
