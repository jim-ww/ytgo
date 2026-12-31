package main

import (
	"net/url"
	"regexp"
	"strings"
)

// playlistID does not match the likes of WL, watch later, which only their
// owner can see.
var playlistID = regexp.MustCompile(`^[\w-]{12,64}$`)

// handle is the name of a channel in links to it.
var handle = regexp.MustCompile(`^@[\p{L}\p{M}\p{N}._·-]+$`)

// parseURL returns s as a URL, also if it lacks the scheme, along with its host
// in lower case.
func parseURL(s string) (u *url.URL, host string) {
	if !strings.Contains(s, "://") {
		s = "https://" + s
	}
	u, err := url.Parse(s)
	if err != nil {
		return &url.URL{}, ""
	}
	return u, strings.ToLower(u.Hostname())
}

func isYouTube(host string) bool {
	switch host {
	case "youtube.com", "www.youtube.com", "m.youtube.com", "music.youtube.com":
		return true
	}
	return false
}

// parseChannel returns the path of the channel that s is a link to or the handle
// of, like "@name" or "channel/UC123". It is empty if s is something else.
func parseChannel(s string) string {
	if handle.MatchString(s) {
		return s
	}
	u, host := parseURL(s)
	if !isYouTube(host) {
		return ""
	}
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	switch kind := parts[0]; {
	case handle.MatchString(kind):
		return kind
	case (kind == "channel" || kind == "c" || kind == "user") && len(parts) > 1:
		return kind + "/" + parts[1]
	}
	return ""
}

// parseLink returns the IDs of the playlist and of the video that s links to,
// either of which may be empty. Both are if s is something else.
func parseLink(s string) (playlist, video string) {
	u, host := parseURL(s)
	video = u.Query().Get("v")
	path := strings.Trim(u.Path, "/")
	switch {
	case isYouTube(host):
		if kind, id, ok := strings.Cut(path, "/"); ok && (kind == "shorts" || kind == "live" || kind == "embed") {
			video = id
		}
	case host == "youtu.be":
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
