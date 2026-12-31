package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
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

	p, err := yt.search(t.Context(), "golang", "")
	if err != nil {
		t.Fatal(err)
	}
	want := []video{{
		ID: "yyUHQIec83I", Title: "Golang Tutorial", Channel: "Nana", ChannelID: "UC123",
		Duration: "3:24:59", Views: "2,564,663 views", Published: "5y ago", Thumbnail: "large",
	}}
	if !slices.Equal(p.videos, want) {
		t.Errorf("videos = %+v, want %+v", p.videos, want)
	}
	if p.next != "more" {
		t.Errorf("next = %q, want %q", p.next, "more")
	}
	if got := (*request)["query"]; got != "golang" {
		t.Errorf("sent query %v", got)
	}

	if _, err := yt.search(t.Context(), "golang", "more"); err != nil {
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
	if !slices.Equal(p.videos, want) {
		t.Errorf("videos = %+v, want %+v", p.videos, want)
	}
	if p.next != "" {
		t.Errorf("next = %q on the last page", p.next)
	}
}

func TestSearchError(t *testing.T) {
	yt, _ := serve(t, http.StatusTooManyRequests, "")
	if _, err := yt.search(t.Context(), "golang", ""); err == nil {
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
	for _, tt := range tests {
		yt, _ := serve(t, http.StatusOK, tt.response)
		_, err := yt.search(t.Context(), "golang", "")
		if (err != nil) != (tt.want != "") || err != nil && !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%s: got error %v, want %q", tt.name, err, tt.want)
		}
		if _, err := yt.search(t.Context(), "golang", "more"); err != nil {
			t.Errorf("%s, as a later page: %v", tt.name, err)
		}
	}
}
