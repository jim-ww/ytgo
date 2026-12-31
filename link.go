package main

import (
	"net/url"
	"regexp"
	"strings"
)

// playlistID does not match the likes of WL, watch later, which only their
// owner can see.
var playlistID = regexp.MustCompile(`^[\w-]{12,64}$`)

// parsePlaylistLink returns the ID of the playlist that s links to, and that of
// the video to start with, if any. The first one is empty if s is something
// else.
func parsePlaylistLink(s string) (id, video string) {
	if !strings.Contains(s, "://") {
		s = "https://" + s
	}
	u, err := url.Parse(s)
	if err != nil {
		return "", ""
	}
	video = u.Query().Get("v")
	switch strings.ToLower(u.Hostname()) {
	case "youtube.com", "www.youtube.com", "m.youtube.com", "music.youtube.com":
	case "youtu.be":
		video = strings.Trim(u.Path, "/")
	default:
		return "", ""
	}
	id = u.Query().Get("list")
	if !playlistID.MatchString(id) {
		return "", ""
	}
	if !videoID.MatchString(video) {
		video = ""
	}
	return id, video
}
