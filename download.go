package main

import (
	"errors"
	"io"
	"os"
	"os/exec"
	"slices"
	"strings"
)

// savedMark starts the lines by which yt-dlp tells that it saved a video.
const savedMark = "ytgo-saved "

// errNothingSaved is for downloads that yt-dlp left out without failing.
var errNothingSaved = errors.New("live streams cannot be downloaded")

// downloadArgs returns the options of yt-dlp to save videos to the download
// directory. Its own config applies too, as when playing.
func downloadArgs(cfg config, cookies []string, videos []video, audioOnly bool) []string {
	args := []string{"--no-warnings", "--no-progress", "--paths", cfg.DownloadDir,
		"--match-filters", "!is_live", // which would go on until the stream ends
		"--print", "after_move:" + savedMark + "%(id)s"}
	if audioOnly {
		args = append(args, "--format", "bestaudio/best", "--extract-audio")
	} else if format := ytdlFormat(config{MaxHeight: cfg.MaxHeight}, false); format != "" {
		args = append(args, "--format", format)
	}
	args = append(append(args, cookies...), "--")
	for _, v := range videos {
		args = append(args, v.url())
	}
	return args
}

// runDownload runs yt-dlp until it is done and returns how many videos it saved.
// If ytgo exits before, yt-dlp still finishes.
func runDownload(args []string) (saved int, err error) {
	// A pipe would break when ytgo exits.
	output, err := os.CreateTemp("", "ytgo-download-*")
	if err != nil {
		return 0, err
	}
	defer os.Remove(output.Name()) // where it is not possible while open
	defer output.Close()

	cmd := exec.Command("yt-dlp", args...)
	cmd.Stdout, cmd.Stderr = output, output
	ownSession(cmd)
	err = cmd.Start()
	os.Remove(output.Name())
	if errors.Is(err, exec.ErrNotFound) {
		return 0, errNoYTDLP
	}
	if err != nil {
		return 0, err
	}
	err = cmd.Wait()

	if _, err := output.Seek(0, io.SeekStart); err != nil {
		return 0, err
	}
	data, readErr := io.ReadAll(output)
	if readErr != nil {
		return 0, readErr
	}
	var messages []string
	for line := range strings.Lines(string(data)) {
		if strings.HasPrefix(line, savedMark) {
			saved++
		} else {
			messages = append(messages, line)
		}
	}
	if err != nil {
		return saved, explain(strings.Join(messages, ""), err)
	}
	if saved == 0 {
		return 0, errNothingSaved
	}
	return saved, nil
}

// download saves the targets as files, or only their audio in that mode.
func (a *app) download() {
	videos := slices.DeleteFunc(onlyVideos(a.targets()), func(v video) bool { return a.downloading[v.ID] })
	if len(videos) == 0 {
		a.status = "Already downloading"
		return
	}
	for _, v := range videos {
		a.downloading[v.ID] = true
	}
	a.tab.marked = nil
	what := videos[0].Title
	if len(videos) > 1 {
		what = countVideos(len(videos))
	}
	a.status = "Downloading " + what + "…"
	args := downloadArgs(a.cfg, a.youtube.cookies, videos, a.library.AudioOnly)
	go func() {
		saved, err := runDownload(args)
		a.post(func() {
			for _, v := range videos {
				delete(a.downloading, v.ID)
			}
			if err != nil {
				a.status = "Download failed: " + err.Error()
				return
			}
			if len(videos) > 1 {
				what = countVideos(saved)
			}
			a.status = "Downloaded " + what + " to " + a.cfg.DownloadDir
		})
	}()
}
