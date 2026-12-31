package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"strings"
	"time"
	"unicode"
)

const quitTimeout = 3 * time.Second

var progressInterval = time.Second // shorter in tests

// playback is an mpv process.
type playback struct {
	videos    []video  // played one after another
	sources   []string // where to play them from, a URL or file
	audioOnly bool
	stopped   bool     // by the user, so its exit status is meaningless
	progress  progress // as last seen by the UI

	cmd    *exec.Cmd
	output bytes.Buffer // what mpv complains about
	conn   net.Conn     // nil if not supported
	done   chan struct{}
}

// progress is how far a playback got.
type progress struct {
	index              int // into videos
	started            bool
	paused             bool
	position, duration int // in seconds, 0 if unknown
	volume             int // compared to the normal 100 %
}

// mpvArgs returns the options that depend on cfg, and what to play.
func mpvArgs(cfg config, videos []video, sources []string, audioOnly bool) []string {
	var args []string
	switch {
	case cfg.CookiesFile != "":
		args = append(args, "--ytdl-raw-options-append=cookies="+cfg.CookiesFile)
	case cfg.CookiesFromBrowser != "":
		args = append(args, "--ytdl-raw-options-append=cookies-from-browser="+cfg.CookiesFromBrowser)
	}
	if format := ytdlFormat(cfg, audioOnly); format != "" {
		args = append(args, "--ytdl-format="+format)
	}
	for i, v := range videos {
		var options []string
		if v.Position > 0 && cfg.Resume {
			options = append(options, fmt.Sprintf("--start=%d", v.Position))
		}
		if sources[i] != v.url() {
			options = append(options, "--force-media-title="+v.Title)
		}
		if len(options) == 0 {
			args = append(args, sources[i])
			continue
		}
		args = append(args, "--{")
		args = append(args, options...)
		args = append(args, sources[i], "--}")
	}
	return args
}

// ytdlFormat returns which formats to prefer, or "" to leave it to mpv.
func ytdlFormat(cfg config, audioOnly bool) string {
	height := ""
	if cfg.MaxHeight > 0 {
		// The question mark lets videos of unknown height pass.
		height = fmt.Sprintf("[height<=?%d]", cfg.MaxHeight)
	}
	any := "bestvideo" + height + "+bestaudio/best" + height + "/best"
	switch {
	case cfg.VideoCacheMB > 0 && audioOnly:
		return "bestaudio[acodec=opus]/bestaudio/best"
	case cfg.VideoCacheMB > 0:
		// The ones that mpv can record.
		return "bestvideo[vcodec^=vp]" + height + "+bestaudio[acodec=opus]/" + any
	case cfg.MaxHeight > 0:
		return any
	}
	return ""
}

// startPlayback launches mpv without attaching it to the terminal. It calls
// notify from another goroutine whenever the progress changes.
func startPlayback(cfg config, videos []video, audioOnly bool, notify func(progress)) (*playback, error) {
	p := &playback{videos: videos, audioOnly: audioOnly}
	p.cmd = exec.Command("mpv", "--msg-level=all=error")
	if audioOnly {
		p.cmd.Args = append(p.cmd.Args, "--no-video")
	} else {
		p.cmd.Args = append(p.cmd.Args, "--force-window=immediate")
	}
	p.cmd.Stdout, p.cmd.Stderr = &p.output, &p.output
	return p, p.start(cfg, notify)
}

// startInTerminal is like startPlayback, but renders the video as text in the
// current terminal.
func startInTerminal(cfg config, videos []video, notify func(progress)) (*playback, error) {
	title := strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, videos[0].Title)
	fmt.Printf("Loading %s…\n", title)

	p := &playback{videos: videos}
	// Messages would mix with the video, so they come through the connection.
	p.cmd = exec.Command("mpv", "--really-quiet", "--vo=tct")
	p.cmd.Stdin, p.cmd.Stdout, p.cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	return p, p.start(cfg, notify)
}

func (p *playback) start(cfg config, notify func(progress)) error {
	conn, started, err := connectMPV(p.cmd)
	if err == nil {
		p.conn = conn
		defer started()
	}
	cache := newVideoCache(cfg)
	for _, v := range p.videos {
		source := cache.find(v.ID, p.audioOnly)
		if source == "" {
			source = v.url()
		} else {
			// Only makes it more likely to be deleted if this fails.
			_ = os.Chtimes(source, time.Time{}, time.Now())
		}
		p.sources = append(p.sources, source)
	}
	p.cmd.Args = append(p.cmd.Args, mpvArgs(cfg, p.videos, p.sources, p.audioOnly)...)
	if err := p.cmd.Start(); err != nil {
		if conn != nil {
			conn.Close()
		}
		return err
	}
	p.done = make(chan struct{})
	go func() {
		defer close(p.done)
		if p.conn == nil {
			return
		}
		if p.cmd.Stderr != &p.output {
			mpvCommand(p.conn, 0, "request_log_messages", "error")
		}
		rec := &recorder{cache: cache, conn: p.conn, videos: p.videos, audioOnly: p.audioOnly}
		watch(p.conn, p.sources, rec, notify, func(message string) { p.output.WriteString(message) })
	}()
	return nil
}

// wait blocks until mpv exits and reports what it complained about, if it
// failed. There are no notifications after that.
func (p *playback) wait() error {
	err := p.cmd.Wait()
	if p.conn != nil {
		// The end of the connection arrives with the exit, unless a process
		// started by mpv survives it.
		p.conn.SetReadDeadline(time.Now().Add(time.Second))
		<-p.done
		p.conn.Close()
	}
	if err == nil {
		return nil
	}
	message := strings.TrimSpace(p.output.String())
	for _, known := range []struct{ sign, meaning string }{
		{"youtube-dl failed: not found", "yt-dlp is required, but was not found"},
		{"Sign in to confirm", "YouTube only plays this when signed in, set cookies_from_browser in the config"},
		{"HTTP Error 429", "too many requests to YouTube, try again later"},
		{"Failed to resolve", "no connection to YouTube"},
		{"Temporary failure in name resolution", "no connection to YouTube"},
	} {
		if strings.Contains(message, known.sign) {
			return errors.New(known.meaning)
		}
	}
	if line, _, _ := strings.Cut(message, "\n"); line != "" {
		return errors.New(line)
	}
	return err
}

// current returns the video that p has got to.
func (p *playback) current() video { return p.videos[min(p.progress.index, len(p.videos)-1)] }

// saved returns whether p plays its current video from the cache.
func (p *playback) saved() bool {
	i := min(p.progress.index, len(p.videos)-1)
	return p.sources[i] != p.videos[i].url()
}

// detach leaves mpv playing on its own when ytgo exits.
func (p *playback) detach() {
	if p.conn != nil {
		// Nobody would check the recording, or end that of a live stream.
		mpvCommand(p.conn, 0, "dump-cache", 0, 0, "")
	}
}

// control sends mpv a command, if it can still take one.
func (p *playback) control(command ...any) { _ = mpvCommand(p.conn, 0, command...) }

// stop makes mpv quit, by force if it does not react.
func (p *playback) stop() {
	p.stopped = true
	if p.conn == nil || mpvCommand(p.conn, 0, "quit") != nil {
		p.cmd.Process.Kill()
		return
	}
	time.AfterFunc(quitTimeout, func() { p.cmd.Process.Kill() })
}

func mpvCommand(w io.Writer, id int, command ...any) error {
	// Otherwise recording would block all further commands.
	async := command[0] == "dump-cache"
	data, err := json.Marshal(map[string]any{"command": command, "request_id": id, "async": async})
	if err != nil {
		return err
	}
	_, err = w.Write(append(data, '\n'))
	return err
}

// Request IDs, by which to tell the answers of mpv apart.
const (
	_ = iota
	pathID
	durationID
	positionID
	cacheID
	recordedID
)

// watch reports changes of the progress through sources, and errors if they were
// requested, until conn is closed.
//
// mpv must not send anything unasked: once ytgo has exited nobody reads it, and
// mpv hangs when the connection is full. So this asks for the position instead
// of having mpv report it for every frame.
func watch(conn io.ReadWriter, sources []string, rec *recorder, notify func(progress), complain func(string)) {
	mpvCommand(conn, 0, "disable_event", "all")
	mpvCommand(conn, 0, "enable_event", "log-message")
	mpvCommand(conn, 0, "observe_property", 1, "pause")
	mpvCommand(conn, 0, "observe_property", 2, "playlist-pos")
	mpvCommand(conn, 0, "observe_property", 3, "volume")

	stop := make(chan struct{})
	defer close(stop)
	go func() {
		ticker := time.NewTicker(progressInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				mpvCommand(conn, pathID, "get_property", "path")
				mpvCommand(conn, durationID, "get_property", "duration")
				mpvCommand(conn, positionID, "get_property", "time-pos")
				mpvCommand(conn, cacheID, "get_property", "demuxer-cache-state")
			case <-stop:
				return
			}
		}
	}()

	defer rec.stop()
	var last progress
	var path string // mpv may still be at the previous one after a skip
	for dec := json.NewDecoder(conn); ; {
		var msg struct {
			Event, Prefix, Text string

			Name      string
			RequestID int `json:"request_id"`
			Error     string
			Data      json.RawMessage
		}
		if dec.Decode(&msg) != nil {
			return
		}
		now := last
		current := last.index < len(sources) && path == sources[last.index]
		// Data is missing or null while there is nothing to tell.
		number, isNumber := decode[float64](msg.Data)
		switch {
		case msg.Event == "log-message":
			complain("[" + msg.Prefix + "] " + msg.Text)
		case msg.Name == "pause":
			now.paused, _ = decode[bool](msg.Data)
		case msg.Name == "volume" && isNumber:
			now.volume = int(number) - 100
		case msg.Name == "playlist-pos" && isNumber && number >= 0 && int(number) != last.index:
			now = progress{index: int(number), paused: last.paused, volume: last.volume}
			rec.stop()
		case msg.RequestID == pathID:
			path, _ = decode[string](msg.Data)
		case msg.RequestID == durationID && isNumber && current:
			now.duration = int(number)
		case msg.RequestID == positionID && isNumber && current:
			now.position, now.started = int(number), true
			if !last.started {
				rec.start(now.index, now.position)
			}
		case msg.RequestID == cacheID && current:
			if state, ok := decode[cacheState](msg.Data); ok {
				rec.update(state)
			}
		case msg.RequestID == recordedID:
			rec.finish()
		}
		if now != last {
			last = now
			notify(now)
		}
	}
}

func decode[T any](data json.RawMessage) (T, bool) {
	var v *T
	if json.Unmarshal(data, &v) != nil || v == nil {
		var zero T
		return zero, false
	}
	return *v, true
}
