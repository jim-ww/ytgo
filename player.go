package main

import "slices"

func (a *app) play(v video, audioOnly bool) {
	if watched := a.library.watched(v.ID); watched != nil {
		v.Position = watched.Position
	}
	if !a.report(a.library.addHistory(v)) {
		return
	}
	a.refreshLibrary()

	if a.cfg.TerminalVideo && !audioOnly {
		a.playInTerminal(v)
		return
	}
	if audioOnly {
		a.stopAudio()
	}
	var p *playback
	p, err := startPlayback(a.cfg, v, audioOnly, func(now progress) {
		a.post(func() { p.progress = now })
	})
	if !a.report(err) {
		return
	}
	a.playing = append(a.playing, p)
	go func() {
		err := p.wait()
		a.post(func() { a.playbackEnded(p, err) })
	}()
}

func (a *app) playInTerminal(v video) {
	if !a.report(a.screen.Suspend()) {
		return
	}
	var last progress
	p, err := startInTerminal(a.cfg, v, func(now progress) { last = now })
	if err == nil {
		err = p.wait()
	}
	if resumeErr := a.screen.Resume(); resumeErr != nil {
		a.report(resumeErr)
		a.quitting = true
	}
	a.redraw()
	if p == nil {
		a.report(err)
		return
	}
	p.progress = last
	a.playbackEnded(p, err)
}

func (a *app) playbackEnded(p *playback, err error) {
	a.playing = slices.DeleteFunc(a.playing, func(other *playback) bool { return other == p })
	a.savePosition(p)
	if err != nil && !p.stopped {
		a.status = "mpv: " + err.Error()
	}
}

// savePosition remembers where to resume the video of p.
func (a *app) savePosition(p *playback) {
	if !p.progress.started || p.progress.duration == 0 {
		return
	}
	if a.report(a.library.setPosition(p.video.ID, resumePosition(p.progress))) {
		a.refreshLibrary()
	}
}

// resumePosition returns 0 if it is not worth resuming, because the video has
// only just begun or is about to end.
func resumePosition(p progress) int {
	const begin = 10 // seconds
	if p.position < begin || p.position >= p.duration*95/100 {
		return 0
	}
	return p.position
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
