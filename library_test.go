package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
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
		first.addToPlaylist(watchLaterName, video{ID: "d"}),
		first.removeHistory(video{ID: "b"}),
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

// A file of a newer version must stay as it is, also if it gets replaced while
// ytgo is running.
func TestLibraryVersion(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data.json")
	if err := os.WriteFile(path, []byte(`{"searches": ["old"]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	lib, err := openLibrary(path)
	if err != nil {
		t.Fatalf("file without a version: %v", err)
	}
	if err := lib.addSearch("new"); err != nil || lib.Version != libraryVersion {
		t.Fatalf("saved version %d, %v", lib.Version, err)
	}

	newer := fmt.Sprintf(`{"version": %d, "searches": [], "invention": 1}`, libraryVersion+1)
	if err := os.WriteFile(path, []byte(newer), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := openLibrary(path); err == nil {
		t.Error("opened a newer file")
	}
	if err := lib.addSearch("more"); err == nil {
		t.Error("changed a newer file")
	}
	if data, err := os.ReadFile(path); string(data) != newer {
		t.Errorf("newer file is now %s, %v", data, err)
	}
}

func TestLibrarySymlink(t *testing.T) {
	dir := t.TempDir()
	target, link := filepath.Join(dir, "dotfiles", "data.json"), filepath.Join(dir, "data.json")
	if err := writeFile(target, []byte("{}")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, link); err != nil {
		t.Skip(err)
	}
	lib, err := openLibrary(link)
	if err != nil {
		t.Fatal(err)
	}
	if err := lib.addSearch("golang"); err != nil {
		t.Fatal(err)
	}
	if got, err := os.Readlink(link); got != target {
		t.Errorf("the link leads to %q, %v", got, err)
	}
	if again, err := openLibrary(target); err != nil || len(again.Searches) != 1 {
		t.Errorf("the target has %+v, %v", again, err)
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

func TestLibraryDates(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data.json")
	const old = `{
		"history": [{"id": "a", "published": "2 years ago", "watched_at": "2020-06-01T00:00:00Z"}],
		"watch_later": [{"id": "b", "published": "3 days ago"}, {"id": "c", "published": "someday"}],
		"playlists": [{"name": "Mix", "videos": [{"id": "d", "published": "1 day ago", "published_at": "2019-01-01T00:00:00Z"}]}]
	}`
	if err := os.WriteFile(path, []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	lib, err := openLibrary(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := lib.History[0].PublishedAt.Year(); got != 2018 {
		t.Errorf("watched video is from %d, want 2018", got)
	}
	if days := time.Since(lib.WatchLater[0].PublishedAt).Hours() / 24; days < 2.9 || days > 3.1 {
		t.Errorf("saved video is %f days old, want 3", days)
	}
	if got := lib.WatchLater[1].PublishedAt; !got.IsZero() {
		t.Errorf("unknown date became %v", got)
	}
	if got := (*lib.playlist("Mix"))[0].PublishedAt.Year(); got != 2019 {
		t.Errorf("known date became %d", got)
	}

	if err := lib.addToPlaylist("Mix", lib.History[0]); err != nil {
		t.Fatal(err)
	}
	added := (*lib.playlist("Mix"))[1]
	if time.Since(added.AddedAt) > time.Minute || !added.WatchedAt.IsZero() {
		t.Errorf("added video is %+v", added)
	}
	if err := lib.addHistory(added); err != nil {
		t.Fatal(err)
	}
	if got := lib.History[0].AddedAt; !got.IsZero() {
		t.Errorf("history has the time %v of a playlist", got)
	}
}

func TestLookupAfterChanges(t *testing.T) {
	lib, err := openLibrary(filepath.Join(t.TempDir(), "data.json"))
	if err != nil {
		t.Fatal(err)
	}
	a, b := testVideo(1), testVideo(2)
	check := func(step string, watchedA, watchedB, savedA bool) {
		t.Helper()
		gotA, gotB := lib.watched(a.ID), lib.watched(b.ID)
		if (gotA != nil) != watchedA || (gotB != nil) != watchedB || lib.isSaved(a.ID) != savedA {
			t.Errorf("%s: watched %v and %v, saved %t", step, gotA, gotB, lib.isSaved(a.ID))
		}
		if gotA != nil && gotA.ID != a.ID || gotB != nil && gotB.ID != b.ID {
			t.Errorf("%s: found the wrong video", step)
		}
	}
	check("empty", false, false, false)
	do := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	do(lib.addHistory(a))
	check("a watched", true, false, false)
	do(lib.addHistory(b))
	check("b watched", true, true, false)
	do(lib.addToPlaylist(watchLaterName, a))
	check("a saved", true, true, true)
	do(lib.removeHistory(b))
	check("b removed", true, false, true)
	do(lib.removeFromPlaylist(watchLaterName, a))
	check("a no longer saved", true, false, false)
}
