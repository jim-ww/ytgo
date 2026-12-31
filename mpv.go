package main

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"unicode"
)

// playback is an mpv process running next to the UI.
type playback struct {
	video     video
	audioOnly bool
	stopped   bool // by the user, so its exit status is meaningless

	cmd    *exec.Cmd
	output bytes.Buffer
}

// mpvCookies returns the mpv options that make yt-dlp use the cookies of cfg.
func mpvCookies(cfg config) []string {
	switch {
	case cfg.CookiesFile != "":
		return []string{"--ytdl-raw-options-append=cookies=" + cfg.CookiesFile}
	case cfg.CookiesFromBrowser != "":
		return []string{"--ytdl-raw-options-append=cookies-from-browser=" + cfg.CookiesFromBrowser}
	}
	return nil
}

// startPlayback launches mpv without attaching it to the terminal.
func startPlayback(cfg config, v video, audioOnly bool) (*playback, error) {
	p := &playback{video: v, audioOnly: audioOnly}
	args := append(mpvCookies(cfg), "--msg-level=all=error")
	if audioOnly {
		args = append(args, "--no-video")
	} else {
		args = append(args, "--force-window=immediate")
	}
	p.cmd = exec.Command("mpv", append(args, "--", v.url())...)
	p.cmd.Stdout = &p.output
	p.cmd.Stderr = &p.output
	return p, p.cmd.Start()
}

// wait blocks until mpv exits and reports what it complained about, if it
// failed.
func (p *playback) wait() error {
	err := p.cmd.Wait()
	if err == nil {
		return nil
	}
	if line, _, _ := strings.Cut(strings.TrimSpace(p.output.String()), "\n"); line != "" {
		return errors.New(line)
	}
	return err
}

func (p *playback) stop() {
	p.stopped = true
	p.cmd.Process.Kill()
}

// playInTerminal renders the video as text in the current terminal and blocks
// until playback ends.
func playInTerminal(cfg config, v video) error {
	// Messages on the terminal would mix with the video.
	log, err := os.CreateTemp("", "ytgo-mpv-*.log")
	if err != nil {
		return err
	}
	defer os.Remove(log.Name())
	defer log.Close()

	title := strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, v.Title)
	fmt.Printf("Loading %s…\n", title)

	args := append(mpvCookies(cfg), "--really-quiet", "--log-file="+log.Name(), "--vo=tct", "--", v.url())
	cmd := exec.Command("mpv", args...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	err = cmd.Run()
	if err != nil {
		if message := firstLogError(log); message != "" {
			return errors.New(message)
		}
	}
	return err
}

// logError matches errors in an mpv log, like "[   1.234][e][module] message".
var logError = regexp.MustCompile(`^\[ *[\d.]+\]\[[ef]\](.+)`)

func firstLogError(log io.Reader) string {
	lines := bufio.NewReader(log)
	for {
		line, err := lines.ReadString('\n')
		if m := logError.FindStringSubmatch(line); m != nil {
			return strings.TrimSpace(m[1])
		}
		if err != nil {
			return ""
		}
	}
}
