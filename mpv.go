package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
)

const quitTimeout = 3 * time.Second

var progressInterval = time.Second // shorter in tests

// playback is an mpv process.
type playback struct {
	video     video // the one it is at
	audioOnly bool
	once      bool     // with other settings than usual, not to be used for more
	stopped   bool     // by the user, so its exit status is meaningless
	progress  progress // as last seen by the UI

	cmd      *exec.Cmd
	cache    *videoCache
	files    map[string]bool // IDs of the videos played from the cache
	output   bytes.Buffer    // what mpv complains about
	conn     net.Conn        // nil if not supported
	commands chan []byte     // to be sent, see control
	done     chan struct{}
}

// progress is how far a playback got.
type progress struct {
	id                 string // of the video
	started            bool
	paused             bool
	position, duration int // in seconds, 0 if unknown
	volume             int // compared to the normal 100 %
}

// mpvArgs returns the options that depend on cfg, and what to play from the given
// index on.
func mpvArgs(cfg config, videos []video, sources []string, start int, audioOnly bool) []string {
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
	if start > 0 {
		args = append(args, fmt.Sprintf("--playlist-start=%d", start))
	}
	for i, v := range videos {
		options := fileOptions(cfg, v, sources[i])
		if len(options) == 0 {
			args = append(args, sources[i])
			continue
		}
		args = append(args, "--{")
		for _, name := range slices.Sorted(maps.Keys(options)) {
			args = append(args, "--"+name+"="+options[name])
		}
		args = append(args, sources[i], "--}")
	}
	return args
}

// fileOptions returns the options of mpv that are only for v.
func fileOptions(cfg config, v video, source string) map[string]string {
	options := make(map[string]string)
	if v.Position > 0 && cfg.Resume {
		options["start"] = strconv.Itoa(v.Position)
	}
	if source != v.url() {
		options["force-media-title"] = v.Title
	}
	return options
}

// source returns where to play v from, a URL or file.
func (p *playback) source(v video) string {
	path := p.cache.find(v.ID, p.audioOnly)
	if path == "" {
		return v.url()
	}
	if p.files == nil {
		p.files = make(map[string]bool)
	}
	p.files[v.ID] = true
	// Only makes it more likely to be deleted if this fails.
	_ = os.Chtimes(path, time.Time{}, time.Now())
	return path
}

// sourceID returns the ID of the video that a source is for.
func sourceID(source string) string {
	if id, ok := strings.CutPrefix(source, (video{}).url()); ok {
		return id
	}
	id, _, _ := strings.Cut(filepath.Base(source), ".")
	return id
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

// startPlayback launches mpv without attaching it to the terminal, to play videos
// from the given index on. It calls notify from another goroutine whenever the progress changes.
func startPlayback(cfg config, videos []video, start int, audioOnly bool, notify func(progress)) (*playback, error) {
	p := &playback{audioOnly: audioOnly}
	p.cmd = exec.Command("mpv", "--msg-level=all=error")
	if audioOnly {
		p.cmd.Args = append(p.cmd.Args, "--no-video")
	} else {
		p.cmd.Args = append(p.cmd.Args, "--force-window=immediate")
	}
	p.cmd.Stdout, p.cmd.Stderr = &p.output, &p.output
	ownSession(p.cmd)
	return p, p.start(cfg, videos, start, notify)
}

// startInTerminal is like startPlayback, but renders the video as text in the
// current terminal.
func startInTerminal(cfg config, videos []video, start int, notify func(progress)) (*playback, error) {
	title := strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, videos[start].Title)
	fmt.Printf("Loading %s…\n", title)

	p := &playback{}
	// Messages would mix with the video, so they come through the connection.
	p.cmd = exec.Command("mpv", "--really-quiet", "--vo=tct")
	p.cmd.Stdin, p.cmd.Stdout, p.cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	return p, p.start(cfg, videos, start, notify)
}

func (p *playback) start(cfg config, videos []video, start int, notify func(progress)) error {
	conn, started, err := connectMPV(p.cmd)
	if err == nil {
		p.conn = conn
		defer started()
	}
	p.cache = newVideoCache(cfg)
	p.video, p.progress.id = videos[start], videos[start].ID
	sources := make([]string, len(videos))
	for i, v := range videos {
		sources[i] = p.source(v)
	}
	p.cmd.Args = append(p.cmd.Args, mpvArgs(cfg, videos, sources, start, p.audioOnly)...)
	if err := p.cmd.Start(); err != nil {
		if conn != nil {
			conn.Close()
		}
		return err
	}
	p.done = make(chan struct{})
	p.commands = make(chan []byte, 4*maxQueue)
	if p.conn != nil {
		go p.send()
	}
	first := p.progress
	go func() {
		defer close(p.done)
		if p.conn == nil {
			return
		}
		if p.cmd.Stderr != &p.output {
			mpvCommand(p.conn, 0, "request_log_messages", "error")
		}
		rec := &recorder{cache: p.cache, conn: p.conn, audioOnly: p.audioOnly}
		watch(p.conn, first, rec, notify, func(message string) { p.output.WriteString(message) })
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
	return explain(p.output.String(), err)
}

var errNoYTDLP = errors.New("yt-dlp is required, but was not found")

// explain returns what the output of mpv or yt-dlp says about why it failed with
// err.
func explain(output string, err error) error {
	message := strings.TrimSpace(output)
	for _, known := range []struct{ sign, meaning string }{
		{"youtube-dl failed: not found", errNoYTDLP.Error()},
		{"Sign in to confirm", "YouTube only allows this when signed in, set cookies_from_browser in the config"},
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

// saved returns whether p plays its current video from the cache.
func (p *playback) saved() bool { return p.files[p.video.ID] }

// detach leaves mpv playing on its own when ytgo exits.
func (p *playback) detach() {
	if p.conn != nil {
		// Nobody would check the recording, or end that of a live stream.
		mpvCommand(p.conn, 0, "dump-cache", 0, 0, "")
	}
}

// resume ends a pause. Unlike with control, mpv has the command when this
// returns, so that ytgo can exit.
func (p *playback) resume() {
	if p.conn != nil {
		mpvCommand(p.conn, 0, "set_property", "pause", false)
	}
}

// control sends mpv a command, if it can still take one.
// It does not wait for mpv, as mpv may be waiting for the UI to take its answers.
func (p *playback) control(command ...any) { p.request(command) }

func (p *playback) request(command any) {
	if data, err := encodeCommand(0, command, false); err == nil {
		select {
		case p.commands <- data:
		case <-p.done:
		}
	}
}

// send passes on the commands of control.
func (p *playback) send() {
	for {
		select {
		case data := <-p.commands:
			if _, err := p.conn.Write(data); err != nil {
				return
			}
		case <-p.done:
			return
		}
	}
}

// insert makes v entry i of the playlist of mpv, which has n so far.
func (p *playback) insert(v video, i, n int) {
	source := p.source(v)
	// By name, as the order of the arguments depends on the version of mpv.
	p.request(map[string]any{
		"name": "loadfile", "url": source, "flags": "append", "options": fileOptions(config{Resume: true}, v, source),
	})
	if i < n {
		p.control("playlist-move", n, i)
	}
}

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
	data, err := encodeCommand(id, command, async)
	if err != nil {
		return err
	}
	_, err = w.Write(data)
	return err
}

// encodeCommand takes the arguments of a command as a list or by name.
func encodeCommand(id int, command any, async bool) ([]byte, error) {
	data, err := json.Marshal(map[string]any{"command": command, "request_id": id, "async": async})
	return append(data, '\n'), err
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

// watch reports how the progress changes from the first one, and errors if they
// were requested, until conn is closed.
//
// mpv must not send anything unasked: once ytgo has exited nobody reads it, and
// mpv hangs when the connection is full. So this asks for the position instead
// of having mpv report it for every frame.
func watch(conn io.ReadWriter, first progress, rec *recorder, notify func(progress), complain func(string)) {
	mpvCommand(conn, 0, "disable_event", "all")
	mpvCommand(conn, 0, "enable_event", "log-message")
	mpvCommand(conn, 0, "observe_property", 1, "pause")
	mpvCommand(conn, 0, "observe_property", 2, "path")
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
	last := first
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
		current := sourceID(path) == last.id
		// Data is missing or null while there is nothing to tell.
		number, isNumber := decode[float64](msg.Data)
		switch {
		case msg.Event == "log-message":
			complain("[" + msg.Prefix + "] " + msg.Text)
		case msg.Name == "pause":
			now.paused, _ = decode[bool](msg.Data)
		case msg.Name == "volume" && isNumber:
			now.volume = int(number) - 100
		case msg.Name == "path":
			if source, ok := decode[string](msg.Data); ok && sourceID(source) != last.id {
				now = progress{id: sourceID(source), paused: last.paused, volume: last.volume}
				rec.stop()
			}
		case msg.RequestID == pathID:
			path, _ = decode[string](msg.Data)
		case msg.RequestID == durationID && isNumber && current:
			now.duration = int(number)
		case msg.RequestID == positionID && isNumber && current:
			now.position, now.started = int(number), true
			if !last.started {
				rec.start(now.id, now.position)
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
