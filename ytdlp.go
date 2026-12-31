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
	ytdlpVideos  = 40
	ytdlpTimeout = 30 * time.Second
)

// askYTDLP lists the videos at source with yt-dlp. It is slower than ytgo
// itself, but quickly gets updated when YouTube changes. If it does not work
// either, the error is reason, for which it is needed.
func (y *youtube) askYTDLP(ctx context.Context, source string, reason error) (page, error) {
	ctx, cancel := context.WithTimeout(ctx, ytdlpTimeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, "yt-dlp", "--ignore-config", "--flat-playlist", "--dump-json",
		"--playlist-items", "1:"+strconv.Itoa(ytdlpVideos), "--", source).Output()
	if err != nil {
		return page{}, reason
	}
	var p page
	for dec := json.NewDecoder(bytes.NewReader(out)); dec.More(); {
		var v struct {
			ID         string  `json:"id"`
			Title      string  `json:"title"`
			Channel    string  `json:"channel"`
			Uploader   string  `json:"uploader"`
			ChannelID  string  `json:"channel_id"`
			Duration   float64 `json:"duration"`
			Views      float64 `json:"view_count"`
			Thumbnails images  `json:"thumbnails"`
		}
		if dec.Decode(&v) != nil {
			return page{}, reason
		}
		p.addVideo(video{
			ID: v.ID, Title: v.Title, Channel: cmp.Or(v.Channel, v.Uploader), ChannelID: v.ChannelID,
			Duration: formatDuration(int64(v.Duration)), Views: formatViews(int64(v.Views)), Thumbnail: v.Thumbnails.largest(),
		})
	}
	return p, nil
}
