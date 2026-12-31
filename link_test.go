package main

import "testing"

func TestParsePlaylistLink(t *testing.T) {
	const id = "PLT1zim-_E9NEHF7GfkgInhE_glOTcK9S-"
	for _, tt := range []struct{ link, id, video string }{
		{"https://www.youtube.com/watch?v=LnG6icGIm0o&list=" + id, id, "LnG6icGIm0o"},
		{"https://youtu.be/LnG6icGIm0o?list=" + id + "&t=5", id, "LnG6icGIm0o"},
		{"https://www.youtube.com/playlist?list=" + id, id, ""},
		{"music.youtube.com/playlist?list=" + id, id, ""},
		{"https://www.youtube.com/watch?v=bad&list=" + id, id, ""},
		{"https://www.youtube.com/watch?v=LnG6icGIm0o", "", ""},
		{"https://www.youtube.com/watch?v=LnG6icGIm0o&list=WL", "", ""},
		{"https://www.youtube.com/playlist?list=../../../../etc", "", ""},
		{"https://example.com/playlist?list=" + id, "", ""},
		{"golang list=" + id, "", ""},
		{"100% go: a tutorial", "", ""},
	} {
		if id, video := parsePlaylistLink(tt.link); id != tt.id || video != tt.video {
			t.Errorf("%q: got %q, %q, want %q, %q", tt.link, id, video, tt.id, tt.video)
		}
	}
}
