package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

const (
	partSuffix   = ".part.mkv"
	partMaxAge   = 24 * time.Hour
	checkTimeout = time.Minute
)

// videoCache keeps videos that mpv has loaded completely, to not load them again
// the next time. The least recently played ones make room for new ones.
type videoCache struct {
	dir   string
	limit int64 // in bytes, 0 to not keep any
}

func newVideoCache(cfg config) *videoCache {
	return &videoCache{dir: cfg.VideoDir, limit: int64(cfg.VideoCacheMB) << 20}
}

func (c *videoCache) path(id string, audioOnly bool) string {
	if audioOnly {
		id += ".audio"
	}
	return filepath.Join(c.dir, id+".mkv")
}

// find returns the file to play a video from, or "" if it is not kept.
func (c *videoCache) find(id string, audioOnly bool) string {
	if c.limit == 0 {
		return ""
	}
	paths := []string{c.path(id, false)}
	if audioOnly {
		paths = append(paths, c.path(id, true))
	}
	for _, path := range paths {
		if _, err := os.Stat(path); err == nil {
			return path
		}
	}
	return ""
}

func (c *videoCache) remove(id string) error {
	var errs error
	for _, audioOnly := range []bool{false, true} {
		if err := os.Remove(c.path(id, audioOnly)); !errors.Is(err, fs.ErrNotExist) {
			errs = errors.Join(errs, err)
		}
	}
	return errs
}

// prune deletes the least recently played videos until the rest is within the
// limit, and what is left of recordings that never ended.
func (c *videoCache) prune() error {
	return pruneDir(c.dir, c.limit, func(info fs.FileInfo) (ours, expired bool) {
		id, _, _ := strings.Cut(info.Name(), ".")
		ours = videoID.MatchString(id) && strings.HasSuffix(info.Name(), ".mkv")
		return ours, strings.HasSuffix(info.Name(), partSuffix) && time.Since(info.ModTime()) > partMaxAge
	})
}

// pruneDir deletes the oldest files in dir until the rest takes at most limit
// bytes, and those that are expired. It leaves files alone that are not ours.
func pruneDir(dir string, limit int64, check func(fs.FileInfo) (ours, expired bool)) error {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var files []fs.FileInfo
	for _, e := range entries {
		info, infoErr := e.Info()
		if infoErr != nil || !info.Mode().IsRegular() {
			continue
		}
		switch ours, expired := check(info); {
		case expired:
			err = errors.Join(err, os.Remove(filepath.Join(dir, info.Name())))
		case ours:
			files = append(files, info)
		}
	}
	slices.SortFunc(files, func(a, b fs.FileInfo) int { return b.ModTime().Compare(a.ModTime()) })
	for _, info := range files {
		if limit -= info.Size(); limit < 0 {
			err = errors.Join(err, os.Remove(filepath.Join(dir, info.Name())))
		}
	}
	return err
}

// recorder makes mpv write a video to the cache while it plays. What mpv loads
// is only complete, and thus of use, if the user does not skip ahead of it.
type recorder struct {
	cache     *videoCache
	conn      io.Writer
	videos    []video
	audioOnly bool

	video  video   // the one being recorded
	part   string  // the file being written, or ""
	ending bool    // asked mpv to complete it
	end    float64 // up to which mpv has loaded without a gap, in seconds
}

// cacheState is what mpv has loaded.
type cacheState struct {
	EOF    bool    `json:"eof-cached"`
	End    float64 `json:"cache-end"`
	Ranges []struct{ Start, End float64 }
}

func (s *cacheState) UnmarshalJSON(data []byte) error {
	type plain cacheState
	raw := struct {
		*plain
		Ranges *[]struct{ Start, End float64 } `json:"seekable-ranges"`
	}{plain: (*plain)(s), Ranges: &s.Ranges}
	return json.Unmarshal(data, &raw)
}

// start records the video at index, unless it is already there or does not play from the start.
func (r *recorder) start(index, position int) {
	v := r.videos[index]
	const beginning = 5 // seconds
	if r.cache.limit == 0 || position > beginning || r.cache.find(v.ID, r.audioOnly) != "" {
		return
	}
	if os.MkdirAll(r.cache.dir, 0o755) != nil {
		return
	}
	f, err := os.CreateTemp(r.cache.dir, v.ID+".*"+partSuffix)
	if err != nil {
		return
	}
	f.Close()
	r.video, r.part, r.end, r.ending = v, f.Name(), 0, false
	// It continues with everything mpv loads from now on.
	mpvCommand(r.conn, 0, "dump-cache", 0, "no", r.part)
}

// update has to be called regularly with the state of the cache of mpv.
func (r *recorder) update(s cacheState) {
	if r.part == "" || r.ending {
		return
	}
	for _, part := range s.Ranges {
		if part.Start > s.End || part.End+1 < s.End {
			continue // not the one mpv is adding to
		}
		if part.Start > r.end+1 {
			r.stop() // skipped ahead
			return
		}
		r.end = max(r.end, part.End)
	}
	// One video must not take the place of all others.
	if info, err := os.Stat(r.part); err != nil || info.Size() > r.cache.limit/2 {
		r.stop()
		return
	}
	if s.EOF && len(s.Ranges) > 0 {
		r.ending = true
		mpvCommand(r.conn, recordedID, "dump-cache", 0, 0, "")
	}
}

// stop gives up on the recording, if there is one.
func (r *recorder) stop() {
	if r.part == "" {
		return
	}
	mpvCommand(r.conn, 0, "dump-cache", 0, 0, "")
	os.Remove(r.part)
	r.part = ""
}

// finish keeps the recording once mpv has completed the file.
func (r *recorder) finish() {
	if r.part == "" {
		return
	}
	part := r.part
	r.part = ""
	go func() {
		// With some codecs, mpv writes files that lack the video.
		if playable(part, r.audioOnly) && os.Rename(part, r.cache.path(r.video.ID, r.audioOnly)) == nil {
			r.cache.prune()
		} else {
			os.Remove(part)
		}
	}()
}

// playable returns whether mpv can play the start and the end of a file.
func playable(path string, audioOnly bool) bool {
	ctx, cancel := context.WithTimeout(context.Background(), checkTimeout)
	defer cancel()
	without := "--no-audio"
	if audioOnly {
		without = "--no-video"
	}
	for _, start := range []string{"0", "95%"} {
		cmd := exec.CommandContext(ctx, "mpv", "--no-config", "--really-quiet", "--vo=null", "--ao=null", "--untimed",
			without, "--start="+start, "--length=0.1", "--", path)
		if cmd.Run() != nil {
			return false
		}
	}
	return true
}
