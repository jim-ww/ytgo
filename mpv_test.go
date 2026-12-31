package main

import (
	"io"
	"net"
	"slices"
	"testing"
)

func TestWatch(t *testing.T) {
	ours, mpv := net.Pipe()
	go io.Copy(io.Discard, mpv) // the commands
	go func() {
		io.WriteString(mpv, `{"request_id":0,"error":"success"}
{"request_id":1,"error":"success","data":"one"}
{"request_id":2,"error":"property unavailable"}
{"request_id":2,"error":"success","data":100.5}
{"event":"log-message","prefix":"cplayer","level":"error","text":"Oh no\n"}
{"request_id":3,"error":"property unavailable"}
{"request_id":3,"error":"success","data":42.7}
{"request_id":3,"error":"success","data":42.9}
{"event":"property-change","id":1,"name":"pause","data":true}
{"event":"property-change","id":2,"name":"playlist-pos","data":-1}
{"event":"property-change","id":2,"name":"playlist-pos","data":0}
{"event":"property-change","id":2,"name":"playlist-pos","data":1}
{"request_id":3,"error":"success","data":43.7}
{"request_id":1,"error":"success","data":"two"}
{"request_id":3,"error":"success","data":3}
`)
		mpv.Close()
	}()
	var got []progress
	var errors string
	rec := &recorder{cache: &videoCache{}, conn: ours, videos: []video{testVideo(1), testVideo(2)}}
	watch(ours, []string{"one", "two"}, rec, func(p progress) { got = append(got, p) }, func(s string) { errors += s })
	want := []progress{
		{duration: 100},
		{duration: 100, started: true, position: 42},
		{duration: 100, started: true, position: 42, paused: true},
		{index: 1, paused: true}, // not at 43 yet, that is still the first one
		{index: 1, paused: true, started: true, position: 3},
	}
	if !slices.Equal(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
	if want := "[cplayer] Oh no\n"; errors != want {
		t.Errorf("errors are %q, want %q", errors, want)
	}
}

func TestResumePosition(t *testing.T) {
	for _, tt := range []struct{ position, duration, want int }{
		{5, 100, 0}, {10, 100, 10}, {94, 100, 94}, {95, 100, 0}, {100, 100, 0},
	} {
		if got := resumePosition(progress{position: tt.position, duration: tt.duration}); got != tt.want {
			t.Errorf("at %d of %d: got %d, want %d", tt.position, tt.duration, got, tt.want)
		}
	}
}

func TestMPVArgs(t *testing.T) {
	a, b := testVideo(1), testVideo(2)
	b.Position = 90
	const any = "bestvideo[height<=?720]+bestaudio/best[height<=?720]/best"
	urls := []string{a.url(), b.url()}
	tests := []struct {
		cfg       config
		sources   []string
		audioOnly bool
		want      []string
	}{
		{config{}, urls, false, urls},
		{config{Resume: true}, urls, false, []string{a.url(), "--{", "--start=90", b.url(), "--}"}},
		{config{CookiesFile: "/c"}, urls, false, append([]string{"--ytdl-raw-options-append=cookies=/c"}, urls...)},
		{config{CookiesFromBrowser: "firefox"}, urls, false, append([]string{"--ytdl-raw-options-append=cookies-from-browser=firefox"}, urls...)},
		{config{MaxHeight: 720}, urls, false, append([]string{"--ytdl-format=" + any}, urls...)},
		{config{MaxHeight: 720, VideoCacheMB: 1}, urls, false, append([]string{"--ytdl-format=bestvideo[vcodec^=vp][height<=?720]+bestaudio[acodec=opus]/" + any}, urls...)},
		{config{VideoCacheMB: 1}, []string{"/v/1.mkv", b.url()}, true, []string{
			"--ytdl-format=bestaudio[acodec=opus]/bestaudio/best", "--{", "--force-media-title=" + a.Title, "/v/1.mkv", "--}", b.url()}},
	}
	for _, tt := range tests {
		if got := mpvArgs(tt.cfg, []video{a, b}, tt.sources, tt.audioOnly); !slices.Equal(got, tt.want) {
			t.Errorf("%+v: got %q, want %q", tt.cfg, got, tt.want)
		}
	}
}
