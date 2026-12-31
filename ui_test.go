package main

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gdamore/tcell/v3"
	"github.com/gdamore/tcell/v3/vt"
)

// fakeMPVLog is set for the test binary to act as mpv, writing its arguments to
// that file.
const fakeMPVLog = "YTGO_FAKE_MPV_LOG"

// fakeMPVPosition is where the fake mpv is in the video.
const fakeMPVPosition = "YTGO_FAKE_MPV_POSITION"

// fakeMPVStays is set for the fake mpv not to skip to the next video, nor to fail.
const fakeMPVStays = "YTGO_FAKE_MPV_STAYS"

func TestMain(m *testing.M) {
	if path := os.Getenv(fakeMPVLog); path != "" {
		os.Exit(fakeMPV(path, os.Args[1:]))
	}
	progressInterval = 20 * time.Millisecond
	os.Exit(m.Run())
}

func fakeMPV(log string, args []string) int {
	if slices.Contains(args, "--length=0.1") {
		return 0 // the check of a recording
	}
	if err := os.WriteFile(log, []byte(strings.Join(args, "\n")), 0o600); err != nil {
		fmt.Println(err)
		return 1
	}
	if strings.HasSuffix(args[len(args)-1], failingVideo) && os.Getenv(fakeMPVStays) == "" {
		fmt.Println("cannot play this")
		return 2
	}
	return fakePlayback(args)
}

// fakePlayback pretends to be 42 seconds into a video of 100 until told to
// quit. With several videos, it soon skips to the next one, once.
func fakePlayback(args []string) int {
	position := cmp.Or(os.Getenv(fakeMPVPosition), "42.7")
	paused, skipped, at := false, false, 0
	var sources []string
	for _, arg := range args {
		if start, ok := strings.CutPrefix(arg, "--playlist-start="); ok {
			at, _ = strconv.Atoi(start)
		}
		if !strings.HasPrefix(arg, "--") {
			sources = append(sources, arg)
		}
	}
	conn := os.NewFile(3, "ipc")
	os.NewFile(4, "other end").Close() // to exit along with the test
	goTo := func(i int) {
		at = i
		fmt.Fprintf(conn, `{"event":"property-change","id":2,"name":"path","data":%q}`+"\n", sources[at])
	}
	for lines := bufio.NewScanner(conn); lines.Scan(); {
		var req struct {
			Command any
			ID      int `json:"request_id"`
		}
		if err := json.Unmarshal(lines.Bytes(), &req); err != nil {
			return 1
		}
		if named, ok := req.Command.(map[string]any); ok { // loadfile
			sources = append(sources, named["url"].(string))
		}
		list, _ := req.Command.([]any)
		number := func(i int) int { return int(list[i].(float64)) }
		command := fmt.Sprintf("%v", list)
		switch {
		case command == "[quit]":
			return 0
		case command == "[cycle pause]":
			paused = !paused
			fmt.Fprintf(conn, `{"event":"property-change","id":1,"name":"pause","data":%t}`+"\n", paused)
		case command == "[seek 10]":
			position = "52.7"
		case command == "[add volume -5]":
			fmt.Fprintln(conn, `{"event":"property-change","id":3,"name":"volume","data":95}`)
		case strings.HasPrefix(command, "[playlist-move"):
			from, to := number(1), number(2)
			current, source := sources[at], sources[from]
			sources = slices.Insert(sources, to, source)
			if to < from {
				from++
			}
			sources = slices.Delete(sources, from, from+1)
			at = slices.Index(sources, current)
		case strings.HasPrefix(command, "[playlist-remove"):
			i := number(1)
			sources = slices.Delete(sources, i, i+1)
			if i == at {
				if at == len(sources) {
					return 0
				}
				goTo(at)
			} else if i < at {
				at--
			}
		case strings.HasPrefix(command, "[playlist-play-index"):
			goTo(number(1))
		case command == "[get_property path]":
			fmt.Fprintf(conn, `{"request_id":%d,"error":"success","data":%q}`+"\n", req.ID, sources[at])
		case command == "[get_property demuxer-cache-state]":
			fmt.Fprintf(conn, `{"request_id":%d,"error":"success","data":{"eof-cached":true,"cache-end":100,"seekable-ranges":[{"start":0,"end":100}]}}`+"\n", req.ID)
		case command == "[get_property duration]":
			fmt.Fprintf(conn, `{"request_id":%d,"error":"success","data":100.5}`+"\n", req.ID)
		case command == "[get_property time-pos]":
			fmt.Fprintf(conn, `{"request_id":%d,"error":"success","data":%s}`+"\n", req.ID, position)
			if at+1 < len(sources) && !skipped && os.Getenv(fakeMPVStays) == "" {
				skipped = true
				goTo(at + 1)
			}
		default:
			fmt.Fprintf(conn, `{"request_id":%d,"error":"success"}`+"\n", req.ID)
		}
		os.WriteFile(os.Getenv(fakeMPVLog)+".queue", []byte(strings.Join(sources, " ")), 0o600)
	}
	return 0
}

// installFakeMPV puts a fake mpv first in PATH and returns the file its
// arguments end up in.
func installFakeMPV(t *testing.T) string {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.Symlink(self, filepath.Join(dir, "mpv")); err != nil {
		t.Skip(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	log := filepath.Join(dir, "args")
	t.Setenv(fakeMPVLog, log)
	return log
}

const failingVideo = "00000000002"

func testVideo(i int) video {
	return video{
		ID: fmt.Sprintf("%011d", i), Title: fmt.Sprintf("Video number %d", i),
		Channel: fmt.Sprintf("Channel %d", i%2), ChannelID: fmt.Sprintf("UCchannel%d", i%2),
	}
}

// fakeYouTube answers searches with videos 1 to 20, then 21 to 25. The query
// "broken" fails. Searches for playlists and channels find two. Every channel has two videos in its feed.
func fakeYouTube(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/oembed" {
		if strings.HasSuffix(r.URL.Query().Get("url"), failingVideo) {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		io.WriteString(w, `{"title":"New title","author_name":"New name"}`)
		return
	}
	if strings.HasSuffix(r.URL.RawQuery, "broken") {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	channel, ok := strings.CutPrefix(r.URL.Query().Get("playlist_id"), "UULF")
	if !ok {
		channel, ok = strings.CutPrefix(r.URL.Query().Get("channel_id"), "UC")
	}
	if ok {
		io.WriteString(w, `<feed xmlns:yt="a" xmlns:media="b">`)
		for i := range 2 {
			fmt.Fprintf(w, feedEntry, fmt.Sprintf("%s-%02d", channel, i), "UC"+channel, "2026-12-22T20:12:56+00:00")
		}
		io.WriteString(w, "</feed>")
		return
	}

	var req struct{ Query, Params, Continuation, BrowseID, PlaylistID, VideoID, URL string }
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Query == "broken" || req.BrowseID == "UCbroken" {
		w.WriteHeader(http.StatusTeapot)
		return
	}
	if seed, ok := strings.CutPrefix(req.PlaylistID, "RD"); ok {
		// Ten videos from the given one on. Those over 90 have no mix.
		first, _ := strconv.Atoi(cmp.Or(req.VideoID, seed))
		if n, _ := strconv.Atoi(seed); n > 90 {
			io.WriteString(w, `{"contents":{"twoColumnWatchNextResults":{}}}`)
			return
		}
		var items []string
		for i := first; i < first+10; i++ {
			v := testVideo(i)
			items = append(items, fmt.Sprintf(`{"playlistPanelVideoRenderer":{"videoId":%q,"title":{"simpleText":%q}}}`, v.ID, v.Title))
		}
		fmt.Fprintf(w, `{"contents":{"twoColumnWatchNextResults":{"playlist":{"playlist":{"title":"Mix of %s","contents":[%s]}}}}}`,
			strings.TrimLeft(seed, "0"), strings.Join(items, ","))
		return
	}
	if req.URL != "" {
		if strings.HasSuffix(req.URL, "@missing") {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		fmt.Fprintf(w, `{"endpoint":{"browseEndpoint":{"browseId":"UC%022d"}}}`, 1)
		return
	}
	if req.VideoID != "" {
		if v := testVideo(3); req.VideoID == v.ID {
			fmt.Fprintf(w, `{"videoDetails":{"videoId":%q,"title":%q,"lengthSeconds":"62","channelId":%q,"author":%q,"viewCount":"1000"},
				"microformat":{"playerMicroformatRenderer":{"publishDate":"2020-01-27T04:41:12-08:00"}}}`, v.ID, v.Title, v.ChannelID, v.Channel)
		} else {
			io.WriteString(w, `{"videoDetails":{}}`)
		}
		return
	}
	from, to, items := 1, 20, []string{}
	if req.Query == "daft punk" && req.Params == "" {
		items = append(items,
			`{"lockupViewModel":{"contentId":"RDEMartist0000","contentImage":{"collectionThumbnailViewModel":{}},
				"metadata":{"lockupMetadataViewModel":{"title":{"content":"Mix - Daft Punk"}}}}}`,
			`{"gridShelfViewModel":{}}`,
			`{"channelRenderer":{"channelId":"UC0000000000000000000001","title":{"simpleText":"Daft Punk"}}}`)
	}
	if req.Continuation != "" {
		from, to = 21, 25
	}
	for i := from; i <= to; i++ {
		v := testVideo(i)
		items = append(items, fmt.Sprintf(`{"videoRenderer":{"videoId":%q,"title":{"simpleText":%q},"longBylineText":{"runs":[
			{"text":%q,"navigationEndpoint":{"browseEndpoint":{"browseId":%q}}}]}}}`, v.ID, v.Title, v.Channel, v.ChannelID))
	}
	switch req.Params {
	case kinds[kindPlaylist].params:
		items = nil
		for i := range 2 {
			items = append(items, fmt.Sprintf(`{"lockupViewModel":{"contentId":"PL%010d","contentImage":{"collectionThumbnailViewModel":{}},
				"metadata":{"lockupMetadataViewModel":{"title":{"content":"Playlist number %[1]d"}}}}}`, i))
		}
	case kinds[kindChannel].params:
		items = nil
		for i := range 2 {
			items = append(items, fmt.Sprintf(`{"channelRenderer":{"channelId":"UC%022d","title":{"simpleText":"Found channel %[1]d"},
				"videoCountText":{"simpleText":"1K subscribers"},"subscriberCountText":{"simpleText":"@found%[1]d"}}}`, i))
		}
	}
	if req.Continuation == "" && req.Params != kinds[kindPlaylist].params && req.Params != kinds[kindChannel].params {
		items = append(items, `{"continuationItemRenderer":{"continuationEndpoint":{"continuationCommand":{"token":"more"}}}}`)
	}
	title := ""
	if id, ok := strings.CutPrefix(req.BrowseID, "VL"); ok {
		title = "Title of " + id
	}
	channelTitle := ""
	if strings.HasPrefix(req.BrowseID, "UC") {
		channelTitle = "Name of the channel"
	}
	fmt.Fprintf(w, `{"contents":{"twoColumnSearchResultsRenderer":{"primaryContents":{"sectionListRenderer":{"contents":[%s]}}}},
		"metadata":{"playlistMetadataRenderer":{"title":%q},"channelMetadataRenderer":{"title":%q}}}`, strings.Join(items, ","), title, channelTitle)
}

// ui drives an app without its event loop.
type ui struct {
	*app
	t testing.TB
}

func newUI(t testing.TB, width, height int) *ui {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("XDG_CACHE_HOME", dir)
	cfg, err := loadConfig("")
	if err != nil {
		t.Fatal(err)
	}
	cfg.DataPath, cfg.ThumbDir = filepath.Join(dir, "data.json"), filepath.Join(dir, "thumbs")
	cfg.VideoDir, cfg.VideoCacheMB = filepath.Join(dir, "videos"), 0
	lib, err := openLibrary(cfg.DataPath)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(fakeYouTube))
	t.Cleanup(srv.Close)

	screen, err := tcell.NewTerminfoScreenFromTty(vt.NewMockTerm(vt.MockOptSize{X: vt.Col(width), Y: vt.Row(height)}))
	if err != nil {
		t.Fatal(err)
	}
	if err := screen.Init(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(screen.Fini)

	a := newApp(cfg, lib)
	a.youtube = &youtube{baseURL: srv.URL, client: srv.Client()}
	a.screen, a.ctx = screen, t.Context()
	return &ui{a, t}
}

// press sends keys, named as by keyName. Anything else is typed.
func (u *ui) press(keys ...string) {
	u.t.Helper()
	named := make(map[string]tcell.Key)
	for key, name := range keyNames {
		named[name] = key
	}
	for _, key := range keys {
		if k, ok := named[key]; ok {
			u.handleEvent(tcell.NewEventKey(k, "", tcell.ModNone))
		} else if letter, ok := strings.CutPrefix(key, "ctrl+"); ok {
			u.handleEvent(tcell.NewEventKey(tcell.KeyRune, letter, tcell.ModCtrl))
		} else {
			for _, r := range key {
				u.handleEvent(tcell.NewEventKey(tcell.KeyRune, string(r), tcell.ModNone))
			}
		}
		u.settle()
	}
}

func (u *ui) click(x, y int) {
	u.t.Helper()
	u.handleEvent(tcell.NewEventMouse(x, y, tcell.ButtonPrimary, tcell.ModNone))
	u.handleEvent(tcell.NewEventMouse(x, y, tcell.ButtonNone, tcell.ModNone))
	u.settle()
}

// settle waits until nothing is loading.
func (u *ui) settle() {
	u.t.Helper()
	u.waitFor(func() bool {
		for _, l := range u.tabs() {
			if l.loading {
				return false
			}
		}
		return true
	})
}

// waitFor applies background updates until done.
func (u *ui) waitFor(done func() bool) {
	u.t.Helper()
	timeout := time.After(10 * time.Second)
	for !done() {
		select {
		case update := <-u.updates:
			update()
		case <-u.screen.EventQ(): // of the screen itself, as tests send none
		case <-time.After(10 * time.Millisecond):
		case <-timeout:
			u.t.Fatalf("timeout, the screen shows:\n%s", u.text())
		}
	}
}

// text draws the screen and returns what is on it.
func (u *ui) text() string {
	u.draw()
	width, height := u.screen.Size()
	var b strings.Builder
	for y := range height {
		line := ""
		for x := 0; x < width; {
			s, _, w := u.screen.Get(x, y)
			line += s
			x += max(w, 1)
		}
		b.WriteString(strings.TrimRight(line, " ") + "\n")
	}
	return b.String()
}

func (u *ui) expect(texts ...string) {
	u.t.Helper()
	screen := u.text()
	for _, s := range texts {
		if !strings.Contains(screen, s) {
			u.t.Fatalf("%q is not on the screen:\n%s", s, screen)
		}
	}
}

func (u *ui) refuse(texts ...string) {
	u.t.Helper()
	screen := u.text()
	for _, s := range texts {
		if strings.Contains(screen, s) {
			u.t.Fatalf("%q is on the screen:\n%s", s, screen)
		}
	}
}

func TestUISearch(t *testing.T) {
	u := newUI(t, 100, 20)
	u.expect("Press / to search YouTube", "Search YouTube")
	u.press("/", "golang", "enter")
	u.expect("▌ Video number 1", "Channel 1", "1/20")
	u.press("j", "j")
	u.expect("3/20")
	u.press("G")
	u.expect("20/25") // loads the next page
	u.press("G")
	u.expect("Video number 25", "25/25")
	u.press("g")
	u.expect("1/25")

	u.refuse("via yt-dlp")
	u.search.ytdlp = true
	u.expect("via yt-dlp  1/25")

	u.press("/", "ctrl+u", "broken", "enter")
	u.expect("418", "Search does not work right now", "retry")
	u.press("r")
	u.expect("418")
	u.press("/", "ctrl+u", "up", "up")
	u.expect("/ golang")
}

func TestUISearchKinds(t *testing.T) {
	log := installFakeMPV(t)
	u := newUI(t, 160, 20)
	u.press("/", "ctrl+t")
	u.expect("1 Search: videos", "Search YouTube for videos")
	u.press("ctrl+t")
	u.expect("1 Search: playlists", "Search YouTube for playlists", "ctrl+t channels")
	u.press("golang", "enter")
	u.expect("▌ Playlist number 0", "1/2", "enter open", "f channels")
	u.refuse("enter play", "playlist  ")
	u.press("w", "p", "P", "v") // are for videos
	if _, err := os.Stat(log); err == nil || u.picker != nil || len(u.library.WatchLater) > 0 {
		t.Error("a playlist was used as a video")
	}
	u.press("j", "enter")
	u.expect("6 Title of PL0000000001", "Video number 1", "enter play")
	u.press("esc")
	u.expect("▌ Playlist number 1")

	u.press("f") // with the same query
	u.expect("1 Search: channels", "▌ Found channel 0", "@found0 · 1K subscribers", "f everything")
	u.press("s")
	u.expect("Subscribed to Found channel 0", "@found0 (subscribed)")
	u.click(5, listTop+itemHeight)
	u.click(5, listTop+itemHeight)
	u.expect("6 Found channel 1", "Video number 1")
	u.press("esc", "y")
	u.expect("Copied https://www.youtube.com/channel/UC0000000000000000000001")

	u.press("f")
	u.expect("▌ Video number 1", "enter play", "f videos")
	u.refuse("Search: ")
}

func TestUISearchEverything(t *testing.T) {
	installFakeMPV(t)
	t.Setenv(fakeMPVStays, "1")
	u := newUI(t, 160, 24)
	u.press("/", "daft punk", "enter")
	u.expect("▌ Mix - Daft Punk", "  Mix", "  Channel", "Video number 1", "1/22", "enter open")

	// Keys for whole lists are only for the videos.
	u.press("j", "j", "M")
	u.expect("20 marked")
	u.refuse("● Mix", "● Daft Punk")
	u.press("esc", "j", "P")
	u.waitFor(func() bool { return u.player != nil && u.player.progress.started })
	u.expect("· 2 of 20: Video number 2")
	u.press("x")
	u.waitFor(func() bool { return u.player == nil })

	u.press("g", "P")
	u.waitFor(func() bool { return u.player != nil && u.player.progress.started })
	u.expect("1 of 10, then a mix")
	u.press("x")
	u.waitFor(func() bool { return u.player == nil })
	u.press("j", "enter")
	u.expect("6 Daft Punk", "Video number 1")
}

func TestUICopyPlaylist(t *testing.T) {
	u := newUI(t, 160, 20)
	copied := func() bool { return strings.HasPrefix(u.status, "Copied") }
	u.press("/", "youtube.com/playlist?list=PL0000000001", "enter")
	u.expect("1/20", "Copy")
	u.press("C")
	u.expect("Copy to new playlist: Title of PL0000000001")
	u.press("enter")
	u.waitFor(copied)
	u.expect("Copied 25 videos to Title of PL0000000001") // all pages
	got := *u.library.playlist("Title of PL0000000001")
	if len(got) != 25 || got[24].ID != testVideo(25).ID || got[0].AddedAt.IsZero() {
		t.Errorf("copied %+v", got)
	}

	// From the search results, under a name that is taken.
	u.press("esc", "/", "ctrl+u", "ctrl+t", "ctrl+t", "x", "enter", "C", "ctrl+u", "Title of PL0000000001", "enter")
	u.expect("there already is a playlist")
	u.press("C", "ctrl+u", "Mix", "enter")
	u.waitFor(copied)
	if got := u.library.playlist("Mix"); got == nil || len(*got) != 25 {
		t.Errorf("copied %+v", got)
	}
	if got := u.unusedPlaylistName("Mix"); got != "Mix (2)" {
		t.Errorf("unused name is %q", got)
	}
}

func TestUIMarks(t *testing.T) {
	u := newUI(t, 200, 20)
	u.press("/", "x", "enter", "m", "j", "m")
	u.expect("● Video number 1", "● Video number 3", "2 marked", "esc unmark")
	u.press("w")
	u.expect("Saved 2 videos to watch later")
	u.refuse("●", "marked")
	u.press("g", "M", "p", "Mix", "enter")
	u.expect("Added 20 videos to Mix")
	u.press("g", "m", "m", "m", "w") // one of them is new
	u.expect("Saved to watch later")

	u.press("3", "enter")
	order := ids(*u.library.playlist(watchLaterName))
	u.press("M", "d")
	u.expect("Removed 3 videos from Watch later", "Nothing saved yet")
	u.press("u")
	if got := ids(*u.library.playlist(watchLaterName)); got != order {
		t.Errorf("restored %s, want %s", got, order)
	}
	u.press("m", "esc")
	u.expect("3 Playlists: Watch later")
}

func TestUILeaveOut(t *testing.T) {
	u := newUI(t, 160, 20)
	u.press("/", "youtube.com/playlist?list=PL0000000001", "enter", "j", "d")
	u.expect("Left out, press u to undo", "2/19")
	u.refuse("Video number 2 ")
	u.press("m", "m", "d")
	u.expect("Left out 2 videos", "▌ Video number 5", "2/17")
	u.press("u")
	u.expect("▌ Video number 5", "4/19", "Video number 3")
	u.press("C", "enter")
	u.waitFor(func() bool { return strings.HasPrefix(u.status, "Copied") })
	u.expect("Copied 24 videos")
}

func TestUIChannelLink(t *testing.T) {
	u := newUI(t, 160, 20)
	open := func() bool { return u.tab == u.channel && !u.channel.loading }
	u.press("/")
	u.expect("or enter a link or @channel")
	for _, s := range []string{"@found", "https://www.youtube.com/@found/videos", "youtube.com/channel/UC" + strings.Repeat("0", 21) + "1"} {
		u.press("/", "ctrl+u", s, "enter")
		u.waitFor(open)
		u.expect("6 Name of the channel", "Video number 1", "1/20")
		if u.opened.ID != "UC0000000000000000000001" {
			t.Errorf("%s opened %+v", s, u.opened)
		}
		u.press("s")
		u.expect("ubscribed")
		u.press("esc")
	}

	u.press("/", "ctrl+u", "@missing", "enter")
	u.waitFor(func() bool { return len(u.search.all) > 0 && !u.search.loading })
	u.expect("There is no channel @missing, these are similar", "1 Search: channels", "Found channel 0")

	// Searching for something else in the meantime.
	u.press("/", "ctrl+u")
	u.search.input.set("@found")
	u.submitSearch()
	u.press("/", "ctrl+u", "golang", "enter")
	time.Sleep(50 * time.Millisecond)
	u.settle()
	if u.tab != u.search {
		t.Error("a lookup that was superseded opened its channel")
	}
}

func TestUIMix(t *testing.T) {
	installFakeMPV(t)
	t.Setenv(fakeMPVStays, "1")
	u := newUI(t, 200, 24)
	if err := u.library.addHistory(testVideo(5)); err != nil {
		t.Fatal(err)
	}
	u.refreshLibrary()
	u.press("esc", "4", "n")
	u.expect("6 Mix of 5", "▌ Video number 5", "1/10")
	u.press("G", "G")
	u.expect("▌ Video number 23", "19/28") // goes on
	u.press("esc")
	u.expect("▌ Video number 5", "Filter History")

	// Playing it, without one that is left out.
	u.press("n", "j", "d", "g", "P")
	u.waitFor(func() bool { return u.player != nil && u.player.progress.started })
	u.expect("1 of 18, then a mix")
	const loaded = "5 7 8 9 10 11 12 13 14 15 16 17 18 19 20 21 22 23"
	if got := numbers(u.queue.all); got != loaded || !u.dropped[testVideo(6).ID] {
		t.Fatalf("queue is %s, want %s, without %v", got, loaded, u.dropped)
	}
	u.press("5", "G", "k", "k", "k", "k", "enter") // only four left
	u.waitFor(func() bool { return len(u.queue.all) > 18 })
	if got, want := numbers(u.queue.all), loaded+" 24 25 26 27 28 29 30 31 32"; got != want {
		t.Fatalf("queue is %s, want %s", got, want)
	}
	if again := newApp(u.cfg, u.library); !again.endless || again.mixID != u.mixID || u.mixID == "" {
		t.Errorf("saved as endless %t with mix %q, want %q", again.endless, again.mixID, u.mixID)
	}

	// Clearing must not fill it up again.
	u.press("D")
	time.Sleep(50 * time.Millisecond)
	u.settle()
	u.refuse("then a mix")
	if len(u.queue.all) != 1 {
		t.Errorf("queue is %s", numbers(u.queue.all))
	}
	u.press("u")
	u.expect("then a mix")

	// Any other queue may go on as well.
	u.press("1", "/", "x", "enter", "m", "P")
	u.waitFor(func() bool {
		return u.player != nil && u.player.video.ID == testVideo(1).ID && u.player.progress.started
	})
	u.refuse("then a mix")
	u.press("E")
	u.expect("The queue goes on with a mix like its last video")
	u.waitFor(func() bool { return len(u.queue.all) > 1 })
	if got, want := numbers(u.queue.all), "1 2 3 4 6 7 8 9 10"; got != want { // but not 5, just played
		t.Errorf("queue is %s, want %s", got, want)
	}
	u.press("x")
	u.waitFor(func() bool { return u.player == nil })
}

func TestUINoMix(t *testing.T) {
	installFakeMPV(t)
	t.Setenv(fakeMPVStays, "1")
	u := newUI(t, 160, 24)
	if err := u.library.addHistory(testVideo(95)); err != nil {
		t.Fatal(err)
	}
	u.refreshLibrary()
	u.press("esc", "4", "n")
	u.expect("YouTube has no mix for this", "There is no mix to show")
	u.press("esc", "E", "enter")
	u.waitFor(func() bool { return u.mixFailed != "" })
	u.expect("Found no mix for the queue to go on with")
	u.press("x")
	u.waitFor(func() bool { return u.player == nil })
}

func TestUIVideoLink(t *testing.T) {
	u := newUI(t, 120, 20)
	u.press("/", "ctrl+t", "https://youtu.be/"+testVideo(3).ID, "enter")
	u.expect("1 Search  ", "▌ Video number 3", "Channel 1 · 1:02 · 1,000 views · ", "1/1", "enter play")
	u.press("/", "ctrl+u", "youtube.com/shorts/"+testVideo(99).ID, "enter") // without details
	u.expect("▌ New title", "New name", "1/1")
	u.press("f")
	u.expect("1 Search: videos", "Press / to search YouTube")

	u.press("/", "ctrl+u", "https://youtu.be/"+failingVideo, "enter")
	u.expect("no longer on YouTube", "This video cannot be loaded", "retry")
}

func TestUIPlaylistLink(t *testing.T) {
	u := newUI(t, 120, 20)
	u.press("/", "https://www.youtube.com/watch?v="+testVideo(3).ID+"&list=PL0123456789", "enter")
	u.expect("6 Title of PL0123456789", "▌ Video number 3", "3/20", "esc back")
	u.press("G")
	u.expect("20/25") // loads the next page
	u.press("c")
	u.expect("6 Title of PL0123456789", "7 Channel 0")
	u.press("esc")
	u.expect("20/25")

	// The channel leads back to the search if the playlist is closed since.
	u.press("c", "6", "esc")
	u.refuse("Title of")
	u.press("6", "esc")
	if u.tab != u.search {
		t.Errorf("back in %q, want the search", u.tab.name)
	}

	u.press("/", "ctrl+u", "youtube.com/playlist?list=PL9876543210", "enter")
	u.expect("6 Title of PL9876543210", "1/20")
}

func TestUIPlaylists(t *testing.T) {
	u := newUI(t, 100, 20)
	u.press("/", "x", "enter", "w")
	u.expect("Saved to watch later", "★")
	u.press("j", "p", "Mix", "enter")
	u.expect("Added to Mix")
	u.press("3")
	u.expect("▌ Watch later", "1 video", "  Mix", "+ New playlist", "enter open")
	u.refuse("Rename", "enter play", "Video number")
	u.press("enter")
	u.expect("3 Playlists: Watch later", "Video number 1", "1/1", "esc back")
	u.press("esc", "j", "enter")
	u.expect("3 Playlists: Mix", "Video number 2")
	u.press("R", "ctrl+u", "Songs", "enter")
	u.expect("3 Playlists: Songs")
	u.press("d")
	u.expect("This playlist is empty")

	u.press("4", "3")
	u.expect("3 Playlists: Songs") // still open
	u.press("3")
	u.expect("▌ Songs", "empty", "Rename", "Delete")
	u.press("w", "c", "P", "y", "d", "r") // are for videos
	u.expect("▌ Songs", "empty", "Watch later", "1 video")

	u.press("j", "enter", "Talks", "enter")
	u.expect("3 Playlists: Talks", "This playlist is empty")
	u.press("esc", "k")
	u.expect("▌ Songs", "Talks")
	u.press("D", "down", "enter")
	u.expect("Deleted Songs", "Talks", "Watch later")
	u.refuse("▌ Songs", "  Songs")
	u.press("/", "talk", "enter", "enter", "D", "down", "enter")
	u.expect("Deleted Talks", "Nothing matches the filter")
	u.press("esc")
	u.expect("Watch later", "+ New playlist")
}

func TestUISort(t *testing.T) {
	u := newUI(t, 100, 20)
	for i, v := range []video{
		{Duration: "10:00", PublishedAt: time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)},
		{Duration: "LIVE"},
		{Duration: "1:00:00", PublishedAt: time.Date(2010, 1, 1, 0, 0, 0, 0, time.UTC)},
	} {
		v.ID, v.Title = testVideo(i).ID, testVideo(i).Title
		if err := errors.Join(u.library.addToPlaylist("Mix", v), u.library.addHistory(v)); err != nil {
			t.Fatal(err)
		}
	}
	u.refreshLibrary()
	order := func(want ...int) {
		t.Helper()
		var videos []video
		for _, i := range want {
			videos = append(videos, testVideo(i))
		}
		if got, want := ids(u.tab.visible), ids(videos); got != want {
			t.Errorf("%s shows %s, want %s", u.tab.name, got, want)
		}
	}

	u.press("esc", "3", "j", "enter")
	order(0, 1, 2)
	u.press("S", "oldest", "enter")
	order(2, 0, 1)
	u.expect("oldest first  1/3", "▌ Video number 2")
	u.press("4")
	order(2, 1, 0)
	u.press("S")
	u.expect("default order ✓")
	u.press("longest", "enter")
	order(2, 0, 1)

	// It is remembered, along with the stored order.
	screen := u.screen
	u.app = newApp(u.cfg, u.library)
	u.screen, u.ctx = screen, t.Context()
	if got := u.library.playlist("Mix"); ids(*got) != testVideo(0).ID+testVideo(1).ID+testVideo(2).ID {
		t.Errorf("stored playlist is now %s", ids(*got))
	}
	u.enterPlaylist("Mix")
	order(2, 0, 1)
	u.openTab(u.history)
	order(2, 0, 1)
	if err := u.library.renamePlaylist("Mix", "Songs"); err != nil || *u.library.playlistOrder("Songs") != "oldest" {
		t.Errorf("the order is lost after renaming, %v", err)
	}
}

// A channel opened from a playlist leads back to it, if it is still there.
func TestUIPlaylistChannel(t *testing.T) {
	u := newUI(t, 100, 20)
	u.press("/", "x", "enter", "w", "3")
	u.click(5, listTop+1)
	u.click(5, listTop+1)
	u.expect("3 Playlists: Watch later")
	u.press("c")
	u.expect("6 Channel 1", "esc back")
	u.press("esc")
	u.expect("▌ Video number 1", "3 Playlists: Watch later")
	u.press("c", "3", "esc", "6", "esc")
	u.expect("▌ Watch later", "+ New playlist")
}

func TestUISubscriptions(t *testing.T) {
	u := newUI(t, 120, 24)
	u.press("/", "x", "enter", "s")
	u.expect("Subscribed to Channel 1")
	u.press("j", "t", "news", "enter")
	u.expect("Subscribed to Channel 0, tagged as news")
	u.press("2")
	u.expect("newest first", "1/4", "2 Subscriptions")
	u.press("T", "news", "enter")
	u.expect("2 Subscriptions: news", "1/2")
	u.press("T", "enter", "S")
	u.expect("newest first ✓", "oldest first")
	u.refuse("longest first", "default order")
	u.press("viewed", "enter")
	u.expect("most viewed first", "1/4")
	u.press("s")
	u.expect("Unsubscribed from", "1/2")
}

func TestUIUnsubscribeKeepsPlace(t *testing.T) {
	u := newUI(t, 160, 24)
	for _, id := range []string{"A", "B", "C"} {
		ch := channel{ID: id, Name: id}
		if err := u.library.setSubscribed(ch, true); err != nil {
			t.Fatal(err)
		}
		u.feedChecks[id] = feedCheck{At: time.Now()}
	}
	var videos []video
	for i, id := range []string{"A", "B", "A", "B", "C", "A"} {
		v := testVideo(i)
		v.ChannelID, v.Channel, v.PublishedAt = id, id, time.Now().Add(-time.Duration(i)*time.Minute)
		videos = append(videos, v)
	}
	u.showFeed(videos)
	u.press("2", "j", "j", "j", "s")
	u.expect("Unsubscribed from B", "▌ Video number 4", "3/4")
}

func TestUIFeedCache(t *testing.T) {
	u := newUI(t, 160, 24)
	u.press("/", "x", "enter", "s", "2")
	u.expect("1/2")

	again := newApp(u.cfg, u.library)
	if got := len(again.subscriptions.visible); got != 2 {
		t.Errorf("%d videos after a restart, want 2", got)
	}

	seen, _ := u.tab.current()
	if err := u.library.addHistory(seen); err != nil {
		t.Fatal(err)
	}
	u.press("H")
	u.expect("(unwatched)", "Hiding watched videos", "1/1")
	if err := u.library.setPosition(seen.ID, 30); err != nil {
		t.Fatal(err)
	}
	u.press("H", "H")
	u.expect("1/2") // not watched to the end
}

func TestUIUndo(t *testing.T) {
	u := newUI(t, 160, 24)
	u.press("/", "x", "enter", "t", "news", "enter", "2", "s")
	u.expect("Unsubscribed from Channel 1, press u to undo", "No videos yet")
	u.press("u")
	u.expect("Undone", "subscribed: news", "1/2")

	for i := range 3 {
		v := testVideo(i)
		if err := errors.Join(u.library.addHistory(v), u.library.addToPlaylist("Mix", v)); err != nil {
			t.Fatal(err)
		}
	}
	history, mix := ids(u.library.History), ids(*u.library.playlist("Mix"))
	u.refreshLibrary()
	u.press("4", "j", "d")
	u.expect("Removed from history", "2/2")
	u.press("u", "3", "j", "enter", "j", "d")
	u.expect("Removed from Mix")
	u.press("u", "u") // the second one does nothing
	if got := ids(u.library.History); got != history {
		t.Errorf("history = %s, want %s", got, history)
	}
	if got := ids(*u.library.playlist("Mix")); got != mix {
		t.Errorf("playlist = %s, want %s", got, mix)
	}
}

func TestUIFeedFails(t *testing.T) {
	u := newUI(t, 100, 20)
	if err := u.library.setSubscribed(channel{ID: "UCbroken", Name: "Broken"}, true); err != nil {
		t.Fatal(err)
	}
	u.press("esc", "2")
	u.expect("No subscription can be loaded right now", "418")
	if err := u.library.setSubscribed(channel{ID: "UCchannel9", Name: "Works"}, true); err != nil {
		t.Fatal(err)
	}
	u.press("r")
	u.expect("1/2", "Could not load 1 of 2 channels: Broken")
}

// Starting again must not load channels that were checked a short time ago,
// also if the last time ended before all of them were.
func TestUIFeedRestart(t *testing.T) {
	u := newUI(t, 100, 20)
	var mu sync.Mutex
	var asked []string
	blocked := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		asked = append(asked, r.URL.RawQuery)
		first := len(asked) <= 3
		mu.Unlock()
		if first && strings.HasSuffix(r.URL.RawQuery, "slow") {
			select {
			case <-blocked:
			case <-r.Context().Done():
			}
			return
		}
		fakeYouTube(w, r)
	}))
	defer srv.Close()
	defer close(blocked)
	for _, id := range []string{"UCchannel1", "UCchannel2", "UCchanslow"} {
		if err := u.library.setSubscribed(channel{ID: id, Name: id}, true); err != nil {
			t.Fatal(err)
		}
	}
	start := func() {
		a := newApp(u.cfg, u.library)
		a.youtube = &youtube{baseURL: srv.URL, client: srv.Client()}
		a.screen, a.ctx = u.screen, u.ctx
		u.app = a
		a.openTab(a.subscriptions)
	}
	count := func() int {
		mu.Lock()
		defer mu.Unlock()
		return len(asked)
	}

	start()
	u.waitFor(func() bool { return len(u.feedChecks) == 2 && count() == 3 })
	u.close()
	u.subscriptions.abort()

	start()
	u.settle()
	u.close()
	if n := count(); n != 4 {
		t.Errorf("%d requests, want only one more than 3: %q", n, asked)
	}
	for range 3 {
		start()
		u.settle()
		u.expect("1/6")
		u.close()
	}
	if n := count(); n != 4 {
		t.Errorf("%d requests, want none with everything loaded: %q", n, asked)
	}
}

func TestUIFilterAndHelp(t *testing.T) {
	u := newUI(t, 100, 20)
	for i := range 12 {
		if err := u.library.addHistory(testVideo(i)); err != nil {
			t.Fatal(err)
		}
	}
	u.refreshLibrary()
	u.press("4", "/", "number 11")
	u.expect("Video number 11", "1/1")
	u.press("enter", "d")
	u.expect("Nothing matches the filter")
	u.press("esc")
	u.expect("1/11")
	u.press("?", "half a page")
	u.expect("ctrl+d", "ctrl+u")
	u.refuse("play video")
	u.press("esc", "q")
	if !u.quitting {
		t.Error("q does not quit")
	}
}

func TestUIMouse(t *testing.T) {
	u := newUI(t, 100, 20)
	u.press("/", "x", "enter")
	u.click(5, listTop+2*itemHeight)
	u.expect("3/20")
	u.handleEvent(tcell.NewEventMouse(5, 5, tcell.WheelDown, tcell.ModNone))
	u.expect("4/20")
	u.click(5, inputRow)
	if !u.typing {
		t.Error("clicking the input does not focus it")
	}
	u.click(strings.Index(strings.Split(u.text(), "\n")[tabRow], "4 History"), tabRow)
	u.expect("Videos you play show up here")
	u.press("1", "p", "Mix", "enter", "p")
	u.expect("Mix")
	u.click(4, listTop+1) // below watch later
	u.expect("Removed from Mix")
}

func TestUIPlay(t *testing.T) {
	log := installFakeMPV(t)
	u := newUI(t, 100, 20)
	stopped := func() bool { return u.player == nil }

	u.press("/", "x", "enter", "a", "enter")
	u.expect("Starting audio: Video number 1", "✓")
	u.waitFor(func() bool { return u.player.progress.started })
	u.expect("Playing audio 0:42 / 1:40: Video number 1")
	u.press("x")
	u.waitFor(stopped)
	u.expect("▶ 0:42")
	args, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	if s := string(args); !strings.Contains(s, "--no-video") || !strings.HasSuffix(s, testVideo(1).url()) {
		t.Errorf("mpv was called with %q", s)
	}

	u.press("j", "enter")
	u.waitFor(stopped)
	u.expect("mpv: cannot play this")
	u.press("4")
	u.expect("Video number 2", "1/2")

	u.press("j")
	u.expect("2/2", "Mode: audio only")
	u.press("a")
	u.expect("Mode: video")
	u.press("enter")
	u.expect("Starting: Video number 1", "1/2") // follows the video to the top
	u.press("x")
	u.waitFor(stopped)
	if args, err := os.ReadFile(log); err != nil || !strings.Contains(string(args), "--start=42") {
		t.Errorf("resumed with %q, %v", args, err)
	}
}

// Quitting asks whether to keep playing, but only while something is.
func TestUIQuitWhilePlaying(t *testing.T) {
	installFakeMPV(t)
	const question = "Keep playing in the background?"
	for _, tt := range []struct {
		keys              []string
		quits, keepsGoing bool
	}{
		{[]string{"q", "y"}, true, true},
		{[]string{"q", "n"}, true, false},
		{[]string{"ctrl+c", "ctrl+c"}, true, false},
		{[]string{"q", "esc"}, false, true},
	} {
		for _, mode := range []string{"", "a"} {
			u := newUI(t, 100, 20)
			u.press("/", "x", "enter", mode, "enter")
			u.waitFor(func() bool { return u.player.progress.started })
			p := u.player
			u.press(tt.keys[0])
			u.expect(question, "y keep playing")
			if u.quitting {
				t.Fatalf("%v quits without an answer", tt.keys)
			}
			u.press(tt.keys[1])
			u.refuse(question)
			if u.quitting != tt.quits {
				t.Errorf("%v: quitting is %t", tt.keys, u.quitting)
			}
			if tt.quits {
				u.close()
			}
			if p.stopped == tt.keepsGoing {
				t.Errorf("%v: stopped is %t", tt.keys, p.stopped)
			}
			p.stop()
			u.waitFor(func() bool { return u.player == nil })
		}
	}
}

func TestUIStartTab(t *testing.T) {
	for _, name := range startTabs {
		u := newUI(t, 100, 20)
		u.cfg.StartTab = name
		u.start("")
		if got := strings.ToLower(u.tab.name); got != name {
			t.Errorf("starts in %q, want %q", got, name)
		}
		if u.typing != (name == "search") {
			t.Errorf("%s: typing is %t", name, u.typing)
		}
	}

	u := newUI(t, 100, 20)
	u.cfg.StartTab = "history"
	u.start("x")
	if u.tab != u.search {
		t.Errorf("a query starts in %q, want the search", u.tab.name)
	}
	u.waitFor(func() bool { return !u.search.loading })
}

// With play_in_background set, quitting does not ask.
func TestUIQuitWithoutAsking(t *testing.T) {
	installFakeMPV(t)
	for mode, stops := range map[string]bool{"always": false, "never": true} {
		u := newUI(t, 100, 20)
		u.cfg.PlayInBackground = mode
		u.press("/", "x", "enter", "a", "enter")
		u.waitFor(func() bool { return u.player.progress.started })
		p := u.player
		u.press("q")
		if !u.quitting {
			t.Errorf("%s: does not quit", mode)
		}
		u.close()
		if p.stopped != stops {
			t.Errorf("%s: stopped is %t", mode, p.stopped)
		}
		p.stop()
		u.waitFor(func() bool { return u.player == nil })
	}
}

// Switching the mode goes on from where it was, in a new mpv that takes the place
// of the one before.
func TestUISwitchMode(t *testing.T) {
	log := installFakeMPV(t)
	u := newUI(t, 100, 20)
	u.cfg.Resume = false
	started := func() bool { return u.player != nil && u.player.progress.started }
	u.press("/", "x", "enter", "enter")
	u.waitFor(started)
	first := u.player
	u.press("a")
	u.expect("Starting audio: Video number 1")
	u.waitFor(started)
	args, err := os.ReadFile(log)
	if s := string(args); err != nil || !strings.Contains(s, "--no-video") || !strings.Contains(s, "--start=42") {
		t.Errorf("mpv was called with %q, %v", s, err)
	}
	if !first.stopped || u.player == first {
		t.Error("the first one is still playing")
	}
	<-first.done
	u.press("j", "j", "j", "enter")
	u.waitFor(func() bool { return u.player.video.ID == testVideo(4).ID && started() })
	u.expect("Playing audio 0:42 / 1:40 · 2 of 2: Video number 4")
	if again, err := openLibrary(u.cfg.DataPath); err != nil || !again.AudioOnly {
		t.Errorf("the mode is not remembered, %v", err)
	}
	u.press("x")
	u.waitFor(func() bool { return u.player == nil })
}

func TestUIVideoCache(t *testing.T) {
	log := installFakeMPV(t)
	t.Setenv(fakeMPVPosition, "1")
	u := newUI(t, 100, 20)
	u.cfg.VideoCacheMB = 1
	u.videos = newVideoCache(u.cfg)
	stopped := func() bool { return u.player == nil }

	u.press("/", "x", "enter")
	u.refuse("↓ ")
	u.press("enter")
	u.waitFor(func() bool { return u.videos.find(testVideo(1).ID, false) != "" })
	u.expect("↓ Channel 1")
	u.press("x")
	u.waitFor(stopped)

	u.press("enter")
	u.waitFor(func() bool { return u.player.progress.started })
	args, err := os.ReadFile(log)
	want := "--force-media-title=Video number 1\n" + u.videos.path(testVideo(1).ID, false)
	if err != nil || !strings.Contains(string(args), want) || strings.Contains(string(args), "https:") {
		t.Errorf("mpv was called with %q, %v, want %q", args, err, want)
	}
	u.press("x")
	u.waitFor(stopped)
}

func TestUIRefetch(t *testing.T) {
	u := newUI(t, 100, 20)
	u.cfg.Thumbnails = "none"
	u.press("/", "x", "enter", "w", "j", "w", "3", "enter", "r")
	done := func() bool { return !strings.HasPrefix(u.status, "Loading") }
	u.waitFor(done)
	u.expect("no longer on YouTube", "Video number 2")
	u.press("j", "r")
	u.waitFor(done)
	u.expect("Updated New title", "New name")
}

func TestUIPlayAll(t *testing.T) {
	log := installFakeMPV(t)
	u := newUI(t, 100, 20)
	u.press("/", "x", "enter", "G", "k", "k", "a", "P")
	u.expect("Starting audio · 18 of 25: Video number 18")
	u.waitFor(func() bool { return u.player.progress.id == testVideo(19).ID && u.player.progress.started })
	u.expect("Playing audio 0:42 / 1:40 · 19 of 25: Video number 19", "▶ 0:42 ")
	u.press("x")
	u.waitFor(func() bool { return u.player == nil })
	if got, want := ids(u.library.History), testVideo(19).ID+testVideo(18).ID; got != want {
		t.Errorf("history = %s, want %s", got, want)
	}

	u.press("4", "P")
	u.waitFor(func() bool { return u.player.progress.started })
	args, err := os.ReadFile(log)
	want := strings.Join([]string{"--{", "--start=42", testVideo(19).url(), "--}", "--{", "--start=42", testVideo(18).url(), "--}"}, "\n")
	if err != nil || !strings.HasSuffix(string(args), want) {
		t.Errorf("mpv was called with %q, %v, want %q at the end", args, err, want)
	}
	u.press("x")
	u.waitFor(func() bool { return u.player == nil })
}

func numbers(videos []video) string {
	var got []string
	for _, v := range videos {
		got = append(got, strings.TrimLeft(v.ID, "0"))
	}
	return strings.Join(got, " ")
}

func TestUIQueue(t *testing.T) {
	log := installFakeMPV(t)
	t.Setenv(fakeMPVStays, "1")
	u := newUI(t, 160, 24)
	// The queue has to be the same here, on the disk, and in mpv.
	check := func(want string) {
		t.Helper()
		if got := numbers(u.queue.all); got != want {
			t.Fatalf("queue is %s, want %s", got, want)
		}
		again := newApp(u.cfg, u.library)
		if got := numbers(again.queue.all); got != want || again.queued != u.queued {
			t.Fatalf("saved queue is %s at %s, want %s at %s", got, again.queued, want, u.queued)
		}
		if u.player == nil {
			return
		}
		var urls []string
		for _, v := range u.queue.all {
			urls = append(urls, v.url())
		}
		var got []byte
		for range 200 {
			if got, _ = os.ReadFile(log + ".queue"); string(got) == strings.Join(urls, " ") {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatalf("mpv has %s, want %s", got, want)
	}
	playing := func(i int) {
		t.Helper()
		u.waitFor(func() bool {
			return u.player != nil && u.player.video.ID == testVideo(i).ID && u.player.progress.started
		})
	}

	// Arranged before playing.
	u.press("/", "x", "enter", "m", "m", "m", "e")
	u.expect("Added 3 videos to the queue", "Mode: video · 3 in the queue")
	u.press("g", "e")
	u.expect("Already in the queue")
	u.press("5", "g", "J")
	u.expect("▌ Video number 1", "J K move", "D clear")
	check("2 1 3")
	u.press("g", "enter")
	playing(2)
	u.expect("Now playing", "1 of 3: Video number 2")
	check("2 1 3")

	// And while playing.
	u.press("1", "G", "g", "j", "j", "j", "e", "j", "e")
	check("2 1 3 4 5")
	u.press("5", "G", "K", "K")
	check("2 1 5 3 4")
	u.press("d")
	u.expect("Removed from the queue, press u to undo")
	check("2 1 3 4")
	u.press("u")
	check("2 1 5 3 4")
	u.press("1", "g", "j", "j", "j", "j", "j", "enter") // comes next, at once
	playing(6)
	check("2 6 1 5 3 4")
	u.press("5", "G", "enter")
	playing(4)
	check("2 6 1 5 3 4")
	u.press("a")
	playing(4)
	u.expect("Playing audio 0:42 / 1:40 · 6 of 6")
	check("2 6 1 5 3 4")
	u.press("g", "enter")
	playing(2)
	u.press("g", "d") // the current one
	playing(6)
	check("6 1 5 3 4")
	u.press("D")
	u.expect("Cleared the queue")
	check("6")
	u.press("u")
	check("6 1 5 3 4")

	// Replacing it can be undone too.
	u.press("1", "g", "m", "m", "P")
	playing(1)
	u.expect("Replaced the queue, press u to undo")
	check("1 2")
	u.press("u")
	playing(6)
	check("6 1 5 3 4")

	// The one after stopping starts over, with what was still to come.
	u.press("x")
	u.waitFor(func() bool { return u.player == nil })
	u.press("1", "G", "g", "j", "j", "j", "j", "j", "j", "enter")
	playing(7)
	check("7 1 5 3 4")
	u.press("x")
	u.waitFor(func() bool { return u.player == nil })
}

func TestUIQueuePlaylists(t *testing.T) {
	installFakeMPV(t)
	t.Setenv(fakeMPVStays, "1")
	u := newUI(t, 160, 24)
	u.press("/", "youtube.com/playlist?list=PL0000000001", "enter", "j", "d", "P")
	u.waitFor(func() bool { return u.player != nil && u.player.progress.started })
	u.expect("2 of 24: Video number 3") // with the pages not loaded before
	u.press("x")
	u.waitFor(func() bool { return u.player == nil })

	u.press("5", "D")
	u.expect("Nothing is queued", "Mode: video")
	if err := u.library.addToPlaylist("Mix", testVideo(1), testVideo(2)); err != nil {
		t.Fatal(err)
	}
	u.refreshLibrary()
	u.press("3", "j", "e")
	u.expect("Added 2 videos to the queue")
	u.press("1", "/", "ctrl+u", "ctrl+t", "ctrl+t", "x", "enter", "e")
	u.waitFor(func() bool { return len(u.queue.all) > 2 })
	u.expect("Added 23 videos to the queue")
}

// TestRealMPV checks that mpv understands the commands. It only runs with
// YTGO_LIVE=1.
func TestRealMPV(t *testing.T) {
	if os.Getenv("YTGO_LIVE") == "" {
		t.Skip("YTGO_LIVE is not set")
	}
	home := t.TempDir()
	t.Setenv("MPV_HOME", home)
	if err := os.WriteFile(filepath.Join(home, "mpv.conf"), []byte("ao=null\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	u := newUI(t, 160, 24)
	u.cfg.VideoCacheMB = 100
	u.videos = newVideoCache(u.cfg)
	const seconds, rate = 60, 8000
	wav := []byte("RIFF\x00\x00\x00\x00WAVEfmt \x10\x00\x00\x00\x01\x00\x01\x00\x40\x1f\x00\x00\x40\x1f\x00\x00\x01\x00\x08\x00data\x00\x53\x07\x00")
	wav = append(wav, bytes.Repeat([]byte{128}, seconds*rate)...)
	for i := range 6 {
		if err := writeFile(u.videos.path(testVideo(i).ID, true), wav); err != nil {
			t.Fatal(err)
		}
	}
	playing := func(i int) {
		t.Helper()
		u.waitFor(func() bool {
			return u.player != nil && u.player.video.ID == testVideo(i).ID && u.player.progress.started
		})
	}
	u.press("/", "x", "enter", "a", "m", "m", "m", "P")
	playing(1)
	if err := u.library.addHistory(testVideo(4)); err != nil {
		t.Fatal(err)
	}
	if err := u.library.setPosition(testVideo(4).ID, 30); err != nil {
		t.Fatal(err)
	}
	u.press("e")
	u.press("5", "G", "K", "K") // 1 4 2 3
	u.press("j", "J")           // 1 4 3 2
	if got := numbers(u.queue.all); got != "1 4 3 2" {
		t.Fatalf("queue is %s", got)
	}
	u.press(">")
	playing(4)
	if at := u.player.progress.position; at < 30 {
		t.Errorf("starts at %d, want 30", at)
	}
	u.press(">")
	playing(3)
	u.press(">")
	playing(2)
	u.press("g", "enter")
	playing(1)
	u.press("g", "d")
	playing(4)
	u.press("1", "G", "g", "j", "j", "j", "j", "enter")
	playing(5)
	if got := numbers(u.queue.all); got != "4 5 3 2" {
		t.Errorf("queue is %s", got)
	}
	u.press("x")
	u.waitFor(func() bool { return u.player == nil })
}

func TestUIControl(t *testing.T) {
	installFakeMPV(t)
	u := newUI(t, 100, 20)
	u.press("/", "x", "enter", "a", "enter")
	now := func() progress { return u.player.progress }
	u.waitFor(func() bool { return now().started })
	u.press(" ")
	u.waitFor(func() bool { return now().paused })
	u.expect("Paused audio 0:42 / 1:40: Video number 1", "space pause")
	u.press(".", "-")
	u.waitFor(func() bool { return now().position == 52 && now().volume == -5 })
	u.press(" ")
	u.waitFor(func() bool { return !now().paused })
	u.expect("Playing audio 0:52 / 1:40 (volume 95%): Video number 1")
	u.press("x")
	u.waitFor(func() bool { return u.player == nil })
	u.refuse("space pause")
}

func TestUIQuality(t *testing.T) {
	log := installFakeMPV(t)
	u := newUI(t, 100, 20)
	u.cfg.VideoCacheMB = 1
	u.videos = newVideoCache(u.cfg)
	u.cfg.MaxHeight, u.cfg.Resume = 1080, false
	v := testVideo(1)
	saved := u.videos.path(v.ID, false)
	if err := writeFile(saved, []byte("saved")); err != nil {
		t.Fatal(err)
	}
	u.press("/", "x", "enter", "enter")
	u.waitFor(func() bool { return u.player.progress.started })

	u.press("v")
	u.expect("Best", "1080p (max_height)", "360p")
	u.press("4", "8", "0", "enter")
	u.waitFor(func() bool { return u.player != nil && u.player.progress.started })
	args, err := os.ReadFile(log)
	want := strings.Join([]string{"--ytdl-format=bestvideo[height<=?480]+bestaudio/best[height<=?480]/best", "--{", "--start=42", v.url(), "--}"}, "\n")
	if err != nil || !strings.HasSuffix(string(args), want) {
		t.Errorf("mpv was called with %q, %v, want %q at the end", args, err, want)
	}
	if data, err := os.ReadFile(saved); string(data) != "saved" {
		t.Errorf("saved copy is %q, %v", data, err)
	}
	if u.cfg.MaxHeight != 1080 {
		t.Errorf("max_height is now %d", u.cfg.MaxHeight)
	}
	u.press("x")
	u.waitFor(func() bool { return u.player == nil })
}

// Holding a key must not draw or load an image for every video on the way.
func TestUIMovingPreview(t *testing.T) {
	u := newUI(t, 100, 30)
	var loads atomic.Int32
	u.images = newImageCache(func(context.Context, video, int, int) ([]byte, error) {
		loads.Add(1)
		return []byte("image"), nil
	}, u.post)
	u.preview.supported = true
	loaded := func() bool {
		u.draw()
		return len(u.images.loading) == 0 && u.preview.drawn
	}

	u.press("/", "golang", "enter")
	u.waitFor(loaded)
	u.preview.rested()

	u.press("j")
	u.draw()
	if !u.preview.drawn {
		t.Error("a single step does not show its image at once")
	}
	u.waitFor(loaded)
	before := loads.Load()
	for range 8 {
		u.press("j")
		u.draw()
		if u.preview.drawn {
			t.Fatal("drew an image while moving")
		}
	}
	if n := loads.Load(); n != before {
		t.Errorf("loaded %d images while moving", n-before)
	}
	select {
	case <-u.preview.rest:
	case <-time.After(10 * time.Second):
		t.Fatal("never comes to rest")
	}
	u.preview.rested()
	u.waitFor(loaded)
}

// The UI has to draw at any size, whatever is on it.
func TestUISizes(t *testing.T) {
	for _, size := range [][2]int{{1, 1}, {5, 3}, {20, 6}, {40, 15}, {60, 40}, {200, 60}} {
		u := newUI(t, size[0], size[1])
		u.preview.supported = false
		u.press("/", "x", "enter", "G")
		u.draw()
		u.press("?", "G")
		u.draw()
	}
}

func TestBindings(t *testing.T) {
	u := newUI(t, 100, 20)
	u.press("/", "x", "enter", "c")
	for _, tab := range u.tabs() {
		u.tab = tab
		used := make(map[string]string)
		for _, b := range u.bindings() {
			for _, key := range b.keys {
				if other, ok := used[key]; ok && !b.off {
					t.Errorf("in %s, %s is both %q and %q", tab.name, key, other, b.help)
				}
				if !b.off {
					used[key] = b.help
				}
			}
		}
	}
}

func TestUITabPreview(t *testing.T) {
	u := newUI(t, 100, 30)
	u.images = newImageCache(func(context.Context, video, int, int) ([]byte, error) {
		return []byte("image"), nil
	}, u.post)
	u.preview.supported = true
	if err := u.library.addHistory(testVideo(9)); err != nil {
		t.Fatal(err)
	}
	u.refreshLibrary()
	u.press("/", "golang", "enter")
	u.waitFor(func() bool {
		u.draw()
		return u.preview.drawn && len(u.images.loading) == 0
	})
	u.preview.rested()

	// The image of the other tab is there already, but input comes first.
	u.press("4")
	u.screen.EventQ() <- tcell.NewEventKey(tcell.KeyRune, "1", tcell.ModNone)
	u.draw()
	if u.preview.drawn {
		t.Error("drew an image with a key waiting")
	}
	<-u.screen.EventQ()
	u.draw()
	if !u.preview.drawn {
		t.Error("the image of the other tab was not loaded ahead of time")
	}
}
