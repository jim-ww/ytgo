package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestImportTakeout(t *testing.T) {
	dir := t.TempDir()
	write := func(name, content string) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	subscriptions := write("abos.csv", "\ufeffKanal-ID,Kanal-URL,Kanaltitel\r\n"+
		"UCsBjURrPoezykLs9EqgamOA,http://www.youtube.com/channel/UCsBjURrPoezykLs9EqgamOA,Fireship\r\n"+
		`UCdBK94H6oZT2Q7l0-b0xmMg,http://www.youtube.com/channel/UCdBK94H6oZT2Q7l0-b0xmMg,"Short, ""Circuit"""`+"\r\n\r\n")
	history := write("watch-history.json", `[
		{"header":"YouTube","title":"Watched Go again","titleUrl":"https://www.youtube.com/watch?v\u003d446E-r0rXHI","time":"2024-05-02T10:00:00.123Z",
		 "subtitles":[{"name":"Fireship","url":"https://www.youtube.com/channel/UCsBjURrPoezykLs9EqgamOA"}]},
		{"header":"YouTube","title":"Watched An ad","titleUrl":"https://www.youtube.com/watch?v=aaaaaaaaaaa","time":"2024-05-02T09:00:00Z","details":[{"name":"From Google Ads"}]},
		{"header":"YouTube Music","title":"Watched A song","titleUrl":"https://music.youtube.com/watch?v=bbbbbbbbbbb","time":"2024-05-02T08:00:00Z"},
		{"header":"YouTube","title":"Viewed a post","titleUrl":"https://www.youtube.com/post/Ugkx","time":"2024-05-02T08:00:00Z"},
		{"header":"YouTube","title":"Watched a video that has been removed","time":"2024-05-02T07:00:00Z"},
		{"header":"YouTube","title":"Watched https://www.youtube.com/watch?v=ccccccccccc","titleUrl":"https://www.youtube.com/watch?v=ccccccccccc","time":"2024-05-02T07:00:00Z"},
		{"header":"YouTube","title":"Watched Another","titleUrl":"https://youtube.com/watch?v=ddddddddddd","time":"2025-05-02T07:00:00Z"},
		{"header":"YouTube","title":"Watched Go","titleUrl":"https://www.youtube.com/watch?v=446E-r0rXHI","time":"2020-01-01T00:00:00Z"}]`)

	lib, err := openLibrary(filepath.Join(dir, "data.json"))
	if err != nil {
		t.Fatal(err)
	}
	for range 2 { // the second time must not change anything
		if err := importFiles(io.Discard, lib, []string{subscriptions, history}); err != nil {
			t.Fatal(err)
		}
		if len(lib.Subscriptions) != 2 || lib.Subscriptions[0].Name != "Fireship" || lib.Subscriptions[1].Name != `Short, "Circuit"` {
			t.Errorf("subscriptions = %+v", lib.Subscriptions)
		}
		if got := ids(lib.History); got != "ddddddddddd"+"446E-r0rXHI" {
			t.Fatalf("history = %s", got)
		}
		want := video{
			ID: "446E-r0rXHI", Title: "Go again", Channel: "Fireship", ChannelID: "UCsBjURrPoezykLs9EqgamOA",
			WatchedAt: time.Date(2024, 5, 2, 10, 0, 0, 123e6, time.UTC),
		}
		if lib.History[1] != want {
			t.Errorf("video = %+v, want %+v", lib.History[1], want)
		}
	}

	for name, content := range map[string]string{
		"history.html": "<html>",
		"broken.json":  "[{",
		"broken.csv":   "a,\"b\nc",
		"playlist.csv": "Video ID,Added\n446E-r0rXHI,2024-05-02\n",
	} {
		if err := importFiles(io.Discard, lib, []string{write(name, content)}); err == nil {
			t.Errorf("no error for %s", name)
		}
	}
	var out strings.Builder
	if err := importFiles(&out, lib, []string{write("empty.db", "")}); err != nil || !strings.Contains(out.String(), "Skipped") {
		t.Errorf("got %q, %v for an empty file", out.String(), err)
	}
}

func TestTrimWatched(t *testing.T) {
	for _, format := range []string{"Watched %s", "Hai guardato %s", "%s angesehen", "Du hast %s angesehen", "Vous avez regardé\u00a0%s", "%s を視聴しました"} {
		var videos []video
		for i := range 12 {
			videos = append(videos, video{Title: fmt.Sprintf(format, fmt.Sprintf("%c tips é%d for %dé", 'a'+i, i, i))})
		}
		trimWatched(videos)
		if got, want := videos[3].Title, "d tips é3 for 3é"; got != want {
			t.Errorf("%s: got %q, want %q", format, got, want)
		}
	}
}
