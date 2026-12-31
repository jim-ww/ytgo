package main

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"os/exec"
	"strconv"
	"time"
)

const (
	ytdlpVideos         = 40
	ytdlpPlaylistVideos = 500
	ytdlpTimeout        = 30 * time.Second
)

// askYTDLP lists up to limit entries at source with yt-dlp. It is slower than ytgo
// itself, but quickly gets updated when YouTube changes. If it does not work
// either, the error is reason, for which it is needed.
func (y *youtube) askYTDLP(ctx context.Context, source string, limit int, reason error) (page, error) {
	ctx, cancel := context.WithTimeout(ctx, ytdlpTimeout)
	defer cancel()
	args := append([]string{"--ignore-config", "--flat-playlist", "--dump-json",
		"--playlist-items", "1:" + strconv.Itoa(limit)}, y.cookies...)
	out, err := exec.CommandContext(ctx, "yt-dlp", append(args, "--", source)...).Output()
	if err != nil {
		return page{}, reason
	}
	p := page{ytdlp: true}
	for dec := json.NewDecoder(bytes.NewReader(out)); dec.More(); {
		var v struct {
			Extractor  string  `json:"ie_key"`
			ID         string  `json:"id"`
			Title      string  `json:"title"`
			Channel    string  `json:"channel"`
			Uploader   string  `json:"uploader"`
			ChannelID  string  `json:"channel_id"`
			Handle     string  `json:"uploader_id"`
			Followers  float64 `json:"channel_follower_count"`
			Duration   float64 `json:"duration"`
			Views      float64 `json:"view_count"`
			Thumbnails images  `json:"thumbnails"`
			Playlist   string  `json:"playlist_title"`
		}
		if dec.Decode(&v) != nil {
			return page{}, reason
		}
		p.title = v.Playlist
		found := video{
			ID: v.ID, Title: v.Title, Channel: cmp.Or(v.Channel, v.Uploader), ChannelID: v.ChannelID,
			Duration: formatDuration(int64(v.Duration)), Views: formatViews(int64(v.Views)), Thumbnail: v.Thumbnails.largest(),
		}
		switch {
		case v.Extractor != "YoutubeTab":
		case v.ID == v.ChannelID:
			found.kind, found.Channel, found.Views = kindChannel, v.Handle, formatCount(int64(v.Followers), "subscribers")
		default:
			found.kind = kindPlaylist
		}
		p.addVideo(found)
	}
	return p, nil
}
