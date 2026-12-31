package main

import (
	"net/url"
	"regexp"
	"strings"
)

// playlistID does not match the likes of WL, watch later, which only their
// owner can see.
var playlistID = regexp.MustCompile(`^[\w-]{12,64}$`)

// parseLink returns the IDs of the playlist and of the video that s links to,
// either of which may be empty. Both are if s is something else.
func parseLink(s string) (playlist, video string) {
	if !strings.Contains(s, "://") {
		s = "https://" + s
	}
	u, err := url.Parse(s)
	if err != nil {
		return "", ""
	}
	video = u.Query().Get("v")
	path := strings.Trim(u.Path, "/")
	switch strings.ToLower(u.Hostname()) {
	case "youtube.com", "www.youtube.com", "m.youtube.com", "music.youtube.com":
		if kind, id, ok := strings.Cut(path, "/"); ok && (kind == "shorts" || kind == "live" || kind == "embed") {
			video = id
		}
	case "youtu.be":
		video = path
	default:
		return "", ""
	}
	playlist = u.Query().Get("list")
	if !playlistID.MatchString(playlist) {
		playlist = ""
	}
	if !videoID.MatchString(video) {
		video = ""
	}
	return playlist, video
}
