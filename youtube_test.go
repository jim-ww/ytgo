package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

const searchResponse = `{"contents":{"twoColumnSearchResultsRenderer":{"primaryContents":{"sectionListRenderer":{"contents":[
	{"itemSectionRenderer":{"contents":[
		{"adSlotRenderer":{}},
		{"videoRenderer":{
			"videoId":"yyUHQIec83I",
			"thumbnail":{"thumbnails":[{"url":"small"},{"url":"large"}]},
			"title":{"runs":[{"text":"Golang "},{"text":"Tutorial"}]},
			"longBylineText":{"runs":[{"text":"Nana","navigationEndpoint":{"browseEndpoint":{"browseId":"UC123"}}}]},
			"publishedTimeText":{"simpleText":"5y ago"},
			"lengthText":{"simpleText":"3:24:59"},
			"viewCountText":{"simpleText":"2,564,663 views"}}},
		{"videoRenderer":{"videoId":"../../../etc"}}]}},
	{"continuationItemRenderer":{"continuationEndpoint":{"continuationCommand":{"token":"more"}}}}]}}}}}`

const channelResponse = `{"onResponseReceivedActions":[{"appendContinuationItemsAction":{"continuationItems":[
	{"richItemRenderer":{"content":{"lockupViewModel":{
		"contentId":"3tpGH3dsvAQ",
		"contentType":"LOCKUP_CONTENT_TYPE_VIDEO",
		"contentImage":{"thumbnailViewModel":{
			"image":{"sources":[{"url":"small"},{"url":"large"}]},
			"overlays":[{"thumbnailBottomOverlayViewModel":{"badges":[{"thumbnailBadgeViewModel":{"text":"1:21"}}]}},{}]}},
		"metadata":{"lockupMetadataViewModel":{
			"title":{"content":"Build a web server"},
			"metadata":{"contentMetadataViewModel":{"metadataRows":[{"metadataParts":[
				{"text":{"content":"13K"}},{"text":{"content":"2y ago"}}]}]}}}}}}}}]}}]}`

// serve returns a client for a fake API that always answers with response, and
// the last request body it received.
func serve(t *testing.T, status int, response string) (*youtube, *map[string]any) {
	t.Helper()
	var request map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		request = nil
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Error(err)
		}
		w.WriteHeader(status)
		io.WriteString(w, response)
	}))
	t.Cleanup(srv.Close)
	return &youtube{baseURL: srv.URL, client: srv.Client()}, &request
}

func TestSearch(t *testing.T) {
	yt, request := serve(t, http.StatusOK, searchResponse)

	p, err := yt.search(t.Context(), "golang", kindVideo, "")
	if err != nil {
		t.Fatal(err)
	}
	want := []video{{
		ID: "yyUHQIec83I", Title: "Golang Tutorial", Channel: "Nana", ChannelID: "UC123",
		Duration: "3:24:59", Views: "2,564,663 views", Published: "5y ago", Thumbnail: "large",
	}}
	for i, v := range p.videos {
		if v.age() != ago(parseAgo(v.Published, time.Now()), time.Now()) {
			t.Errorf("published %q became %v", v.Published, v.PublishedAt)
		}
		p.videos[i].PublishedAt = time.Time{}
	}
	if !slices.Equal(p.videos, want) {
		t.Errorf("videos = %+v, want %+v", p.videos, want)
	}
	if p.next != "more" {
		t.Errorf("next = %q, want %q", p.next, "more")
	}
	if got := (*request)["query"]; got != "golang" {
		t.Errorf("sent query %v", got)
	}

	if _, err := yt.search(t.Context(), "golang", kindVideo, "more"); err != nil {
		t.Fatal(err)
	}
	if got := (*request)["continuation"]; got != "more" {
		t.Errorf("sent continuation %v", got)
	}
}

func TestChannelVideos(t *testing.T) {
	yt, _ := serve(t, http.StatusOK, channelResponse)

	p, err := yt.channelVideos(t.Context(), channel{ID: "UC123", Name: "Go"}, "token")
	if err != nil {
		t.Fatal(err)
	}
	want := []video{{
		ID: "3tpGH3dsvAQ", Title: "Build a web server", Channel: "Go", ChannelID: "UC123",
		Duration: "1:21", Views: "13K views", Published: "2y ago", Thumbnail: "large",
	}}
	for i, v := range p.videos {
		if v.age() != ago(parseAgo(v.Published, time.Now()), time.Now()) {
			t.Errorf("published %q became %v", v.Published, v.PublishedAt)
		}
		p.videos[i].PublishedAt = time.Time{}
	}
	if !slices.Equal(p.videos, want) {
		t.Errorf("videos = %+v, want %+v", p.videos, want)
	}
	if p.next != "" {
		t.Errorf("next = %q on the last page", p.next)
	}
}

func TestSearchKinds(t *testing.T) {
	section := `{"contents":{"twoColumnSearchResultsRenderer":{"primaryContents":{"sectionListRenderer":{"contents":[{"itemSectionRenderer":{"contents":[%s]}}]}}}}}`
	thumbnail := `{"image":{"sources":[{"url":"cover"}]},"overlays":[{"thumbnailOverlayBadgeViewModel":{"thumbnailBadges":[{"thumbnailBadgeViewModel":{"text":"24 lessons"}}]}},{}]}`
	link := `"commandRuns":[{"onTap":{"innertubeCommand":{"browseEndpoint":{"browseId":"UC123"}}}}]`
	for _, tt := range []struct {
		kind           kind
		params, result string
		want           video
	}{
		{kindPlaylist, "EgIQAw==", `{"lockupViewModel":{"contentId":"PL0123456789","contentType":"LOCKUP_CONTENT_TYPE_COURSE",
			"contentImage":{"collectionThumbnailViewModel":{"primaryThumbnail":{"thumbnailViewModel":` + thumbnail + `}}},
			"metadata":{"lockupMetadataViewModel":{"title":{"content":"Learn Go"},"metadata":{"contentMetadataViewModel":{"metadataRows":[
				{"metadataParts":[{"text":{"content":"Nana",` + link + `}},{"text":{"content":"Course",` + link + `}}]}]}}}}}}`,
			video{kind: kindPlaylist, ID: "PL0123456789", Title: "Learn Go", Channel: "Nana", ChannelID: "UC123", Duration: "24 lessons", Thumbnail: "cover"}},
		{kindChannel, "EgIQAg==", `{"channelRenderer":{"channelId":"UCsBjURrPoezykLs9EqgamOA","title":{"simpleText":"Fireship"},
			"thumbnail":{"thumbnails":[{"url":"small"},{"url":"large"}]},
			"videoCountText":{"simpleText":"4M subscribers"},"subscriberCountText":{"simpleText":"@Fireship"}}},
			{"channelRenderer":{"channelId":"../../../etc"}}`,
			video{kind: kindChannel, ID: "UCsBjURrPoezykLs9EqgamOA", Title: "Fireship", Channel: "@Fireship", ChannelID: "UCsBjURrPoezykLs9EqgamOA", Views: "4M subscribers", Thumbnail: "large"}},
	} {
		yt, request := serve(t, http.StatusOK, strings.Replace(section, "%s", tt.result, 1))
		p, err := yt.search(t.Context(), "golang", tt.kind, "")
		if err != nil || !slices.Equal(p.videos, []video{tt.want}) {
			t.Errorf("%s: got %+v, %v, want %+v", tt.kind, p.videos, err, tt.want)
		}
		if got := (*request)["params"]; got != tt.params {
			t.Errorf("%s: sent params %v, want %s", tt.kind, got, tt.params)
		}
	}
}

func TestSearchArtist(t *testing.T) {
	yt, request := serve(t, http.StatusOK, `{"contents":{"twoColumnSearchResultsRenderer":{"primaryContents":{"sectionListRenderer":{"contents":[
		{"itemSectionRenderer":{"contents":[
			{"officialCardViewModel":{
				"header":{"pageHeaderViewModel":{
					"title":{"dynamicTextViewModel":{"text":{"content":"Daft Punk "}}},
					"image":{"contentPreviewImageViewModel":{"image":{"sources":[{"url":"avatar"}]}}},
					"metadata":{"contentMetadataViewModel":{"metadataRows":[
						{"metadataParts":[{"text":{"content":"@daftpunk"}}]},
						{"metadataParts":[{"text":{"content":"7.25M subscribers"}},{"text":{"content":"352 videos"}}]}]}},
					"rendererContext":{"commandContext":{"onTap":{"innertubeCommand":{"browseEndpoint":{"browseId":"UC_kRDKYrUlrbtrSiyu5Tflg"}}}}}}},
				"contents":[{"horizontalShelfViewModel":{"items":[
					{"lockupViewModel":{"contentId":"RDEMni3jl65KF37F9JYsJM8DGg","contentImage":{"collectionThumbnailViewModel":{}},
						"metadata":{"lockupMetadataViewModel":{"title":{"content":"Mix - Daft Punk"}}}}},
					{"lockupViewModel":{"contentId":"a5uQMwRMHcs","contentType":"LOCKUP_CONTENT_TYPE_VIDEO"}}]}}]}},
			{"gridShelfViewModel":{}},
			{"videoRenderer":{"videoId":"yyUHQIec83I"}}]}}]}}}}}`)
	p, err := yt.search(t.Context(), "daft punk", kindAny, "")
	want := []video{
		{kind: kindChannel, ID: "UC_kRDKYrUlrbtrSiyu5Tflg", Title: "Daft Punk", Channel: "@daftpunk", ChannelID: "UC_kRDKYrUlrbtrSiyu5Tflg", Views: "7.25M subscribers", Thumbnail: "avatar"},
		{kind: kindPlaylist, ID: "RDEMni3jl65KF37F9JYsJM8DGg", Title: "Mix - Daft Punk"},
		{ID: "yyUHQIec83I"},
	}
	if err != nil || !slices.Equal(p.videos, want) {
		t.Errorf("got %+v, %v, want %+v", p.videos, err, want)
	}
	if params, ok := (*request)["params"]; ok {
		t.Errorf("sent params %v", params)
	}
}

const playlistResponse = `{"metadata":{"playlistMetadataRenderer":{"title":"Talks"}},
	"contents":{"twoColumnBrowseResultsRenderer":{"tabs":[{"tabRenderer":{"content":{"sectionListRenderer":{"contents":[{"itemSectionRenderer":{"contents":[
	{"lockupViewModel":{
		"contentId":"3tpGH3dsvAQ",
		"contentType":"LOCKUP_CONTENT_TYPE_VIDEO",
		"metadata":{"lockupMetadataViewModel":{
			"title":{"content":"Build a web server"},
			"metadata":{"contentMetadataViewModel":{"metadataRows":[
				{"metadataParts":[{"text":{"content":"Go","commandRuns":[{"onTap":{"innertubeCommand":{"browseEndpoint":{"browseId":"UC123"}}}}]}}]},
				{"metadataParts":[{"text":{"content":"13K views"}},{"text":{"content":"2 years ago"}}]}]}}}}}},
	{"continuationItemViewModel":{"continuationCommand":{"innertubeCommand":{"continuationCommand":{"token":"more"}}}}}]}}]}}}}]}}}`

const mixResponse = `{"contents":{"twoColumnWatchNextResults":{"playlist":{"playlist":{"title":"Mix","contents":[
	{"playlistPanelVideoRenderer":{"videoId":"3tpGH3dsvAQ","title":{"simpleText":"Build a web server"},"lengthText":{"simpleText":"1:21"}}}]}}}}}`

func TestPlaylistVideos(t *testing.T) {
	yt, request := serve(t, http.StatusOK, playlistResponse)
	p, err := yt.playlistVideos(t.Context(), "PL123", "")
	if err != nil {
		t.Fatal(err)
	}
	if (*request)["browseId"] != "VLPL123" {
		t.Errorf("sent %v", *request)
	}
	if p.title != "Talks" || p.next != "more" || ids(p.videos) != "3tpGH3dsvAQ" {
		t.Fatalf("got %+v", p)
	}
	if v := p.videos[0]; v.Channel != "Go" || v.ChannelID != "UC123" || v.Views != "13K views" || v.PublishedAt.IsZero() {
		t.Errorf("got %+v", v)
	}

	yt, request = serve(t, http.StatusOK, mixResponse)
	p, err = yt.playlistVideos(t.Context(), "RD123", "")
	if err != nil || p.title != "Mix" || ids(p.videos) != "3tpGH3dsvAQ" || p.videos[0].Duration != "1:21" {
		t.Errorf("mix: got %+v, %v", p, err)
	}
	if (*request)["playlistId"] != "RD123" {
		t.Errorf("sent %v", *request)
	}
}

func TestSearchError(t *testing.T) {
	yt, _ := serve(t, http.StatusTooManyRequests, "")
	if _, err := yt.search(t.Context(), "golang", kindVideo, ""); err == nil {
		t.Error("no error for status 429")
	}
}

func TestUnexpectedResponse(t *testing.T) {
	section := func(items string) string {
		return `{"contents":{"twoColumnSearchResultsRenderer":{"primaryContents":{"sectionListRenderer":{"contents":[
			{"itemSectionRenderer":{"contents":[` + items + `]}}]}}}}}`
	}
	unknown := `{"newRenderer":{}}`
	tests := []struct{ name, response, want string }{
		{"no results", section(unknown), ""},
		{"channel without videos", `{"contents":{"twoColumnBrowseResultsRenderer":{"tabs":[{"tabRenderer":{}}]}}}`, ""},
		{"nothing known", `{"contents":{"newResults":{}}}`, "unexpected response"},
		{"renamed videos", section(strings.Repeat(unknown+",", 9) + unknown), "unexpected response"},
		{"missing channel", `{"alerts":[{"alertRenderer":{"text":{"simpleText":"This channel does not exist."}}}]}`, "does not exist"},
	}
	t.Setenv("PATH", "") // no yt-dlp to help out
	for _, tt := range tests {
		yt, _ := serve(t, http.StatusOK, tt.response)
		_, err := yt.search(t.Context(), "golang", kindVideo, "")
		if (err != nil) != (tt.want != "") || err != nil && !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%s: got error %v, want %q", tt.name, err, tt.want)
		}
		if _, err := yt.search(t.Context(), "golang", kindVideo, "more"); err != nil {
			t.Errorf("%s, as a later page: %v", tt.name, err)
		}
	}
}

func TestYTDLPHelpsOut(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("needs a shell")
	}
	dir := t.TempDir()
	script := `#!/bin/sh
echo "$@" >> "$YTDLP_LOG"
echo '{"id":"yyUHQIec83I","title":"Tutorial","channel":null,"uploader":"Nana","channel_id":"UC123","duration":62.0,"view_count":1000,"thumbnails":[{"url":"large"}]}'
echo '{"id":"446E-r0rXHI","title":"Other","channel":null,"duration":null,"view_count":null}'
`
	if err := os.WriteFile(filepath.Join(dir, "yt-dlp"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	log := filepath.Join(dir, "log")
	t.Setenv("YTDLP_LOG", log)
	t.Setenv("PATH", dir)
	for _, status := range []int{http.StatusOK, http.StatusBadRequest} {
		yt, _ := serve(t, status, `{"contents":{"newResults":{}}}`)
		p, err := yt.search(t.Context(), "golang", kindVideo, "")
		want := []video{
			{ID: "yyUHQIec83I", Title: "Tutorial", Channel: "Nana", ChannelID: "UC123", Duration: "1:02", Views: "1,000 views", Thumbnail: "large"},
			{ID: "446E-r0rXHI", Title: "Other"},
		}
		if err != nil || !slices.Equal(p.videos, want) {
			t.Errorf("got %+v, %v, want %+v", p.videos, err, want)
		}
		p, err = yt.channelVideos(t.Context(), channel{ID: "UC5", Name: "Five"}, "")
		if err != nil || len(p.videos) != 2 || p.videos[1].Channel != "Five" || p.videos[1].ChannelID != "UC5" {
			t.Errorf("channel: got %+v, %v", p.videos, err)
		}

		// The second time must not run it again.
		before, _ := os.ReadFile(log)
		p, err = yt.search(t.Context(), "golang", kindVideo, "")
		if err != nil || !p.ytdlp || !slices.Equal(p.videos, want) {
			t.Errorf("again: got %+v, %v", p, err)
		}
		if p, err = yt.channelVideos(t.Context(), channel{ID: "UC5", Name: "Five"}, ""); err != nil || !p.ytdlp {
			t.Errorf("channel again: got %+v, %v", p, err)
		}
		if after, _ := os.ReadFile(log); len(before) == 0 || !bytes.Equal(before, after) {
			t.Errorf("yt-dlp ran again, or never: %q, then %q", before, after)
		}
	}

	for _, tt := range []struct {
		cfg  config
		want string
	}{
		{config{CookiesFile: "/c.txt"}, "--cookies /c.txt -- ytsearch40:rust"},
		{config{CookiesFromBrowser: "firefox"}, "--cookies-from-browser firefox -- ytsearch40:rust"},
	} {
		if _, err := newYouTube(tt.cfg).askYTDLP(t.Context(), "ytsearch40:rust", ytdlpVideos, errUnexpected); err != nil {
			t.Error(err)
		}
		if ran, _ := os.ReadFile(log); !strings.HasSuffix(strings.TrimSpace(string(ran)), tt.want) {
			t.Errorf("yt-dlp ran with %q, want %q at the end", ran, tt.want)
		}
	}
}

func TestRecentPages(t *testing.T) {
	yt, request := serve(t, http.StatusOK, searchResponse)
	for i := range 3 {
		*request = nil
		p, err := yt.search(t.Context(), "golang", kindVideo, "")
		if err != nil || len(p.videos) != 1 || p.next != "more" {
			t.Fatalf("got %+v, %v", p, err)
		}
		if p.videos[0].Title != "Golang Tutorial" {
			t.Errorf("got %+v", p.videos)
		}
		p.videos[0].Title = "changed" // must not affect the next time
		if asked := *request != nil; asked != (i == 0) {
			t.Errorf("search %d: request made: %v", i+1, asked)
		}
	}
	if yt.search(t.Context(), "rust", kindVideo, ""); *request == nil {
		t.Error("no request for another search")
	}
}

// TestLive checks against the real YouTube whether it still works as expected.
// It only runs with YTGO_LIVE=1.
func TestLive(t *testing.T) {
	if os.Getenv("YTGO_LIVE") == "" {
		t.Skip("YTGO_LIVE is not set")
	}
	ch := channel{ID: "UCsBjURrPoezykLs9EqgamOA", Name: "Fireship"}
	yt := newYouTube(config{})
	complete := func(t *testing.T, videos []video, err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		if len(videos) < 10 {
			t.Fatalf("only %d videos", len(videos))
		}
		for _, v := range videos[:5] {
			if v.Title == "" || v.Channel == "" || v.ChannelID == "" || v.Views == "" {
				t.Errorf("incomplete: %+v", v)
			}
		}
	}
	t.Run("search", func(t *testing.T) {
		t.Setenv("PATH", "")
		p, err := yt.search(t.Context(), "golang", kindVideo, "")
		complete(t, p.videos, err)
		p, err = yt.search(t.Context(), "golang", kindVideo, p.next)
		complete(t, p.videos, err)
	})
	t.Run("everything", func(t *testing.T) {
		t.Setenv("PATH", "")
		p, err := yt.search(t.Context(), "daft punk", kindAny, "")
		complete(t, onlyVideos(p.videos), err)
		labels := ""
		for _, v := range p.videos {
			labels += v.label() + " "
		}
		if !strings.Contains(labels, "Channel Mix") {
			t.Errorf("neither channel nor mix of the artist, only %q", labels)
		}
		p, err = yt.search(t.Context(), "daft punk", kindAny, p.next)
		complete(t, onlyVideos(p.videos), err)
	})
	for _, k := range []kind{kindPlaylist, kindChannel} {
		t.Run(k.String(), func(t *testing.T) {
			path := os.Getenv("PATH")
			check := func(p page, err error) {
				t.Helper()
				if err != nil || len(p.videos) < 10 {
					t.Fatalf("got %+v, %v", p, err)
				}
				for _, v := range p.videos {
					if v.kind != k || v.Title == "" || v.ChannelID == "" || v.Thumbnail == "" {
						t.Errorf("incomplete: %+v", v)
					}
				}
			}
			t.Setenv("PATH", "")
			p, err := yt.search(t.Context(), "golang", k, "")
			check(p, err)
			check(yt.search(t.Context(), "golang", k, p.next))

			t.Setenv("PATH", path)
			broken, _ := serve(t, http.StatusOK, `{}`)
			p, err = broken.search(t.Context(), "golang", k, "")
			check(p, err)
			if !p.ytdlp {
				t.Error("not from yt-dlp")
			}
		})
	}
	t.Run("channel", func(t *testing.T) {
		t.Setenv("PATH", "")
		p, err := yt.channelVideos(t.Context(), ch, "")
		complete(t, p.videos, err)
		p, err = yt.channelVideos(t.Context(), ch, p.next)
		complete(t, p.videos, err)
	})
	t.Run("handle", func(t *testing.T) {
		for _, path := range []string{"@Fireship", "c/Fireship", "channel/" + ch.ID} {
			if got, err := yt.channel(t.Context(), path); err != nil || got.ID != ch.ID || got.Name != ch.Name {
				t.Errorf("%s: got %+v, %v", path, got, err)
			}
		}
		if got, err := yt.channel(t.Context(), "@nosuchhandle_zzz123"); !errors.Is(err, errNotFound) {
			t.Errorf("missing: got %+v, %v", got, err)
		}
	})
	t.Run("video", func(t *testing.T) {
		t.Setenv("PATH", "")
		for _, id := range []string{"LnG6icGIm0o", "446E-r0rXHI", "dQw4w9WgXcQ", "jNQXAC9IVRw"} {
			p, err := yt.video(t.Context(), id)
			if err != nil || ids(p.videos) != id || p.videos[0].Title == "" || p.videos[0].Duration == "" || p.videos[0].ChannelID == "" || p.videos[0].PublishedAt.IsZero() {
				t.Errorf("%s: got %+v, %v", id, p, err)
			}
		}
		if p, err := yt.video(t.Context(), "aaaaaaaaaaa"); err == nil {
			t.Errorf("missing video: got %+v", p)
		} else {
			t.Log(err)
		}
	})
	t.Run("playlist", func(t *testing.T) {
		path := os.Getenv("PATH")
		t.Setenv("PATH", "")
		id := "UU" + ch.ID[2:]
		p, err := yt.playlistVideos(t.Context(), id, "")
		complete(t, p.videos, err)
		if p.title == "" {
			t.Error("no title")
		}
		p, err = yt.playlistVideos(t.Context(), id, p.next)
		complete(t, p.videos, err)
		if p, err = yt.playlistVideos(t.Context(), "RDdQw4w9WgXcQ", ""); err != nil || len(p.videos) < 10 || p.title == "" {
			t.Errorf("mix: got %+v, %v", p, err)
		}
		t.Setenv("PATH", path)
		p, err = yt.askYTDLP(t.Context(), youtubeURL+"/playlist?list="+id, 10, errUnexpected)
		complete(t, p.videos, err)
		if p.title == "" {
			t.Error("no title from yt-dlp")
		}
	})
	t.Run("mix", func(t *testing.T) {
		const id = "RDLnG6icGIm0o"
		var all []video
		token := ""
		for range 4 {
			p, err := yt.mix(t.Context(), id, token)
			if err != nil || p.next == "" {
				t.Fatalf("got %+v, %v", p, err)
			}
			all, token = appendNew(all, p.videos), p.next
		}
		if len(all) < 40 {
			t.Errorf("only %d videos in 4 pages", len(all))
		}
		more, _, err := yt.moreOfMix(t.Context(), id, []string{all[len(all)-1].ID}, idSet(all))
		if err != nil || len(more) == 0 || !slices.Equal(more, without(more, idSet(all))) {
			t.Errorf("more: got %+v, %v", more, err)
		}
		if _, err := yt.mix(t.Context(), "RD446E-r0rXHI", ""); err != nil && !errors.Is(err, errNoMix) {
			t.Error(err)
		}
	})
	t.Run("feed", func(t *testing.T) {
		videos, err := yt.rss(t.Context(), "channel_id="+ch.ID, true)
		complete(t, videos, err)
	})
	t.Run("feed without shorts", func(t *testing.T) {
		videos, err := yt.rss(t.Context(), "playlist_id=UULF"+ch.ID[2:], true)
		complete(t, videos, err)
	})
	t.Run("yt-dlp", func(t *testing.T) {
		p, err := yt.askYTDLP(t.Context(), "ytsearch10:golang", 10, errUnexpected)
		complete(t, p.videos, err)
	})
}

func TestDegradation(t *testing.T) {
	t.Setenv("PATH", "") // no yt-dlp
	const feed = `<feed xmlns:yt="a"><entry><yt:videoId>aaaaaaaaaaa</yt:videoId></entry></feed>`
	ch := channel{ID: "UC1", Name: "One"}
	for _, status := range []int{http.StatusForbidden, http.StatusTooManyRequests, http.StatusServiceUnavailable} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if agent := r.UserAgent(); agent != userAgent {
				t.Errorf("user agent is %q", agent)
			}
			if r.Method == http.MethodPost {
				w.WriteHeader(status)
				return
			}
			io.WriteString(w, feed)
		}))
		yt := &youtube{baseURL: srv.URL, client: srv.Client()}
		if p, err := yt.channelVideos(t.Context(), ch, ""); err != nil || ids(p.videos) != "aaaaaaaaaaa" || p.videos[0].Channel != "One" {
			t.Errorf("channel with status %d: got %+v, %v, want the feed", status, p.videos, err)
		}
		if _, err := yt.search(t.Context(), "golang", kindVideo, ""); err == nil {
			t.Errorf("no error for a search with status %d", status)
		}
		srv.Close()
		if _, err := yt.search(t.Context(), "golang", kindVideo, ""); !errors.Is(err, errOffline) {
			t.Errorf("without a server: got %v, want %v", err, errOffline)
		}
	}
}
