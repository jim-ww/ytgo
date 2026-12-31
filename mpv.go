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

const (
	progressInterval = time.Second
	quitTimeout      = 3 * time.Second
)

// playback is an mpv process.
type playback struct {
	video     video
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
	started            bool
	paused             bool
	position, duration int // in seconds, 0 if unknown
}

// mpvArgs returns the options that depend on cfg and v, and the URL.
func mpvArgs(cfg config, v video) []string {
	var args []string
	switch {
	case cfg.CookiesFile != "":
		args = append(args, "--ytdl-raw-options-append=cookies="+cfg.CookiesFile)
	case cfg.CookiesFromBrowser != "":
		args = append(args, "--ytdl-raw-options-append=cookies-from-browser="+cfg.CookiesFromBrowser)
	}
	if v.Position > 0 && cfg.Resume {
		args = append(args, fmt.Sprintf("--start=%d", v.Position))
	}
	return append(args, "--", v.url())
}

// startPlayback launches mpv without attaching it to the terminal. It calls
// notify from another goroutine whenever the progress changes.
func startPlayback(cfg config, v video, audioOnly bool, notify func(progress)) (*playback, error) {
	p := &playback{video: v, audioOnly: audioOnly}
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
func startInTerminal(cfg config, v video, notify func(progress)) (*playback, error) {
	title := strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, v.Title)
	fmt.Printf("Loading %s…\n", title)

	p := &playback{video: v}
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
	p.cmd.Args = append(p.cmd.Args, mpvArgs(cfg, p.video)...)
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
		watch(p.conn, notify, func(message string) { p.output.WriteString(message) })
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
	if strings.Contains(message, "youtube-dl failed: not found") {
		return errors.New("yt-dlp is required, but was not found")
	}
	if line, _, _ := strings.Cut(message, "\n"); line != "" {
		return errors.New(line)
	}
	return err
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
	data, err := json.Marshal(map[string]any{"command": command, "request_id": id})
	if err != nil {
		return err
	}
	_, err = w.Write(append(data, '\n'))
	return err
}

// watch reports changes of the progress, and errors if they were requested,
// until conn is closed.
//
// mpv must not send anything unasked: once ytgo has exited nobody reads it, and
// mpv hangs when the connection is full. So this asks for the position instead
// of having mpv report it for every frame.
func watch(conn io.ReadWriter, notify func(progress), complain func(string)) {
	const positionID = 1
	mpvCommand(conn, 0, "disable_event", "all")
	mpvCommand(conn, 0, "enable_event", "log-message")
	mpvCommand(conn, 0, "observe_property", 1, "duration")
	mpvCommand(conn, 0, "observe_property", 2, "pause")

	stop := make(chan struct{})
	defer close(stop)
	go func() {
		ticker := time.NewTicker(progressInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				mpvCommand(conn, positionID, "get_property", "time-pos")
			case <-stop:
				return
			}
		}
	}()

	var last progress
	for dec := json.NewDecoder(conn); ; {
		var msg struct {
			Event, Prefix, Text string

			Name      string
			RequestID int `json:"request_id"`
			Data      any
		}
		if dec.Decode(&msg) != nil {
			return
		}
		if msg.Event == "log-message" {
			complain("[" + msg.Prefix + "] " + msg.Text)
			continue
		}
		now := last
		switch data := msg.Data.(type) {
		case float64:
			if msg.RequestID == positionID {
				now.position, now.started = int(data), true
			} else if msg.Name == "duration" {
				now.duration = int(data)
			}
		case bool:
			if msg.Name == "pause" {
				now.paused = data
			}
		}
		if now != last {
			last = now
			notify(now)
		}
	}
}
