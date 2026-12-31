package main

import (
	"slices"
)

func (a *app) play(v video, audioOnly bool) {
	if !a.report(a.library.addHistory(v)) {
		return
	}
	// Playing from the history moves the video to its top.
	a.refreshLibrary()
	if a.tab == a.history {
		a.history.moveTo(slices.IndexFunc(a.history.visible, func(h video) bool { return h.ID == v.ID }))
	}

	if a.cfg.TerminalVideo && !audioOnly {
		a.playInTerminal(v)
		return
	}
	if audioOnly {
		a.stopAudio()
	}
	p, err := startPlayback(a.cfg, v, audioOnly)
	if !a.report(err) {
		return
	}
	a.playing = append(a.playing, p)
	go func() {
		err := p.wait()
		a.post(func() {
			a.playing = slices.DeleteFunc(a.playing, func(other *playback) bool { return other == p })
			if err != nil && !p.stopped {
				a.status = "mpv: " + err.Error()
			}
		})
	}()
}

func (a *app) playInTerminal(v video) {
	if !a.report(a.screen.Suspend()) {
		return
	}
	err := playInTerminal(a.cfg, v)
	if resumeErr := a.screen.Resume(); resumeErr != nil {
		a.report(resumeErr)
		a.quitting = true
		return
	}
	if err != nil {
		a.status = "mpv: " + err.Error()
	}
	a.redraw()
}

// stopPlayback stops what was started last.
func (a *app) stopPlayback() {
	if n := len(a.playing); n > 0 {
		a.playing[n-1].stop()
	}
}

// stopAudio stops audio, which has no window to close it with.
func (a *app) stopAudio() {
	for _, p := range a.playing {
		if p.audioOnly {
			p.stop()
		}
	}
}
