package main

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The files in testdata were written by nedb, the database of FreeTube. They
// include replaced and deleted records.
func TestImportFreetube(t *testing.T) {
	lib, err := openLibrary(filepath.Join(t.TempDir(), "data.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := lib.setSubscribed(channel{ID: "UCsBjURrPoezykLs9EqgamOA", Name: "Mine"}, true); err != nil {
		t.Fatal(err)
	}

	paths, err := filepath.Glob("testdata/freetube/*.db")
	if err != nil {
		t.Fatal(err)
	}
	for range 2 { // the second time must not change anything
		if err := importFreetube(io.Discard, lib, paths); err != nil {
			t.Fatal(err)
		}

		var names []string
		for _, ch := range lib.Subscriptions {
			names = append(names, ch.Name+"["+strings.Join(ch.Tags, ",")+"]")
		}
		if got := strings.Join(names, ","); got != "Mine[Dev],TechWorld with Nana[],Go[Dev]" {
			t.Errorf("subscriptions = %s", got)
		}

		if got := ids(lib.History); got != "446E-r0rXHI"+"yyUHQIec83I" {
			t.Fatalf("history = %s", got)
		}
		want := video{
			ID: "446E-r0rXHI", Title: "Go in 100 Seconds", Channel: "Fireship", ChannelID: "UCsBjURrPoezykLs9EqgamOA",
			Duration: "2:30", Views: "2,397,423 views",
			PublishedAt: time.UnixMilli(1633046400000).UTC(), WatchedAt: time.UnixMilli(1730000000000).UTC(), Position: 99,
		}
		if lib.History[0] != want {
			t.Errorf("video = %+v, want %+v", lib.History[0], want)
		}

		if got := ids(lib.WatchLater); got != "3tpGH3dsvAQ"+"446E-r0rXHI" {
			t.Errorf("watch later = %s", got)
		}
		if len(lib.Playlists) != 2 {
			t.Fatalf("playlists = %+v", lib.Playlists)
		}
		if got := ids(*lib.playlist("Favorites")); got != "yyUHQIec83I"+"446E-r0rXHI" {
			t.Errorf("favorites = %s", got)
		}
		if got := ids(*lib.playlist("Übung – №1")); got != "3tpGH3dsvAQ" {
			t.Errorf("other playlist = %s", got)
		}
	}
}

func TestImportFreetubeIsAllOrNothing(t *testing.T) {
	dir := t.TempDir()
	lib, err := openLibrary(filepath.Join(dir, "data.json"))
	if err != nil {
		t.Fatal(err)
	}
	broken := filepath.Join(dir, "broken.db")
	if err := os.WriteFile(broken, []byte("not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := importFreetube(io.Discard, lib, []string{"testdata/freetube/history.db", broken}); err == nil {
		t.Error("no error for a broken file")
	}
	if len(lib.History) != 0 {
		t.Errorf("imported %d videos despite the error", len(lib.History))
	}
}

func TestFormatDuration(t *testing.T) {
	for seconds, want := range map[int64]string{0: "", 5: "0:05", 150: "2:30", 3723: "1:02:03"} {
		if got := formatDuration(seconds); got != want {
			t.Errorf("formatDuration(%d) = %q, want %q", seconds, got, want)
		}
	}
}

func TestReadOldFreetubeSubscriptions(t *testing.T) {
	const old = `{"channelId":"UCsBjURrPoezykLs9EqgamOA","channelName":"Fireship","channelThumbnail":"x",` +
		`"profile":[{"value":"All Channels"},{"value":"Dev"}],"_id":"1"}`
	var d freetubeData
	if found, err := d.readFreetube(strings.NewReader(old)); err != nil || !found {
		t.Fatalf("got %v, %v", found, err)
	}
	if len(d.subscriptions) != 1 || d.subscriptions[0].Name != "Fireship" || strings.Join(d.subscriptions[0].Tags, ",") != "Dev" {
		t.Errorf("subscriptions = %+v", d.subscriptions)
	}
}
