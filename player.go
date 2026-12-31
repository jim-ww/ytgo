package main

import "slices"

// maxQueue limits how many videos to hand to mpv at once.
const maxQueue = 500

// playFrom plays the selected video and those below it.
func (a *app) playFrom(audioOnly bool) {
	if len(a.tab.visible) > 0 {
		videos := a.tab.visible[a.tab.selected:]
		a.play(slices.Clone(videos[:min(len(videos), maxQueue)]), audioOnly)
	}
}

// play plays videos one after another.
func (a *app) play(videos []video, audioOnly bool) { a.playWith(a.cfg, videos, audioOnly) }

// playInQuality plays v in at most the given height, whatever the config says.
// If v is playing already, this takes over from there.
func (a *app) playInQuality(v video, height int) {
	cfg := a.cfg
	cfg.MaxHeight = height
	// A saved copy may have another quality, and this one is not to replace it.
	cfg.VideoCacheMB = 0

	videos := []video{v}
	for _, p := range a.playing {
		if !p.audioOnly && !p.stopped && p.current().ID == v.ID {
			a.savePosition(p)
			videos = slices.Clone(p.videos[p.progress.index:])
			cfg.Resume = true
			p.stop()
			break
		}
	}
	a.playWith(cfg, videos, false)
}

func (a *app) playWith(cfg config, videos []video, audioOnly bool) {
	for i := range videos {
		videos[i].Position = 0
		if watched := a.library.watched(videos[i].ID); watched != nil {
			videos[i].Position = watched.Position
		}
	}
	if !a.report(a.library.addHistory(videos[0])) {
		return
	}
	a.refreshLibrary()

	if cfg.TerminalVideo && !audioOnly {
		a.playInTerminal(cfg, videos)
		return
	}
	if audioOnly {
		a.stopAudio()
	}
	var p *playback
	p, err := startPlayback(cfg, videos, audioOnly, func(now progress) {
		a.post(func() { a.progressed(p, now) })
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

func (a *app) playInTerminal(cfg config, videos []video) {
	if !a.report(a.screen.Suspend()) {
		return
	}
	var seen []progress // to catch up with, as nothing else runs until then
	p, err := startInTerminal(cfg, videos, func(now progress) { seen = append(seen, now) })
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
	for _, now := range seen {
		a.progressed(p, now)
	}
	a.playbackEnded(p, err)
}

// progressed notes the progress of p, and what it plays next in the history.
func (a *app) progressed(p *playback, now progress) {
	next := now.index != p.progress.index
	if next {
		a.savePosition(p)
	}
	p.progress = now
	if next && a.report(a.library.addHistory(p.current())) {
		a.refreshLibrary()
	}
}

func (a *app) playbackEnded(p *playback, err error) {
	a.playing = slices.DeleteFunc(a.playing, func(other *playback) bool { return other == p })
	a.savePosition(p)
	if err != nil && !p.stopped {
		a.status = "mpv: " + err.Error()
		if p.saved() {
			a.status = "The saved copy did not play, try again to stream it"
			a.report(a.videos.remove(p.current().ID))
		}
	}
}

// savePosition remembers where to resume the video of p.
func (a *app) savePosition(p *playback) {
	if !p.progress.started || p.progress.duration == 0 {
		return
	}
	if a.report(a.library.setPosition(p.current().ID, resumePosition(p.progress))) {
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

// controlled returns the playback that keys control, which is the one started
// last, or nil if there is none or it cannot be controlled.
func (a *app) controlled() *playback {
	if n := len(a.playing); n > 0 && a.playing[n-1].conn != nil {
		return a.playing[n-1]
	}
	return nil
}

// stopAudio stops audio, which has no window to close it with.
func (a *app) stopAudio() {
	for _, p := range a.playing {
		if p.audioOnly {
			p.stop()
		}
	}
}
