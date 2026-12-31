package main

import "slices"

// maxQueue limits how many videos to hand to mpv at once.
const maxQueue = 500

// playFrom plays the selected video and those below it.
func (a *app) playFrom() {
	if len(a.tab.visible) > 0 {
		videos := a.tab.visible[a.tab.selected:]
		a.play(slices.Clone(videos[:min(len(videos), maxQueue)]))
	}
}

// play plays videos one after another, instead of what is playing.
func (a *app) play(videos []video) {
	for i := range videos {
		videos[i].Position = 0
		if watched := a.library.watched(videos[i].ID); watched != nil && a.cfg.Resume {
			videos[i].Position = watched.Position
		}
	}
	a.playWith(a.cfg, videos)
}

// playInQuality plays v in at most the given height, whatever the config says.
// If v is playing already, this takes over from there.
func (a *app) playInQuality(v video, height int) {
	cfg := a.cfg
	cfg.MaxHeight = height
	// A saved copy may have another quality, and this one is not to replace it.
	cfg.VideoCacheMB = 0
	a.setAudioOnly(false)
	if p := a.player; p != nil && !p.stopped && p.current().ID == v.ID {
		a.playWith(cfg, p.rest())
		return
	}
	a.playWith(cfg, []video{v})
}

func (a *app) setAudioOnly(on bool) {
	if a.library.AudioOnly != on {
		a.report(a.library.update(func() { a.library.AudioOnly = on }))
	}
}

// toggleAudioOnly switches between playing videos and only their audio, also for
// what is playing.
func (a *app) toggleAudioOnly() {
	a.setAudioOnly(!a.library.AudioOnly)
	if p := a.player; p != nil && !p.stopped {
		a.playWith(a.cfg, p.rest())
	}
}

// playWith plays videos from their positions.
func (a *app) playWith(cfg config, videos []video) {
	cfg.Resume = true // the positions are those wanted
	a.replacePlayer()
	if !a.report(a.library.addHistory(videos[0])) {
		return
	}
	a.refreshLibrary()

	if cfg.TerminalVideo && !a.library.AudioOnly {
		a.playInTerminal(cfg, videos)
		return
	}
	var p *playback
	p, err := startPlayback(cfg, videos, a.library.AudioOnly, func(now progress) {
		a.post(func() { a.progressed(p, now) })
	})
	if !a.report(err) {
		return
	}
	a.player = p
	go func() {
		err := p.wait()
		a.post(func() { a.playbackEnded(p, err) })
	}()
}

// replacePlayer stops what is playing to make place for something else.
func (a *app) replacePlayer() {
	if p := a.player; p != nil {
		a.savePosition(p)
		p.stop()
		a.player = nil
	}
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
	a.player = p
	for _, now := range seen {
		a.progressed(p, now)
	}
	a.playbackEnded(p, err)
}

// progressed notes the progress of p, and what it plays next in the history.
func (a *app) progressed(p *playback, now progress) {
	if p != a.player {
		return // replaced
	}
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
	if p != a.player {
		return // replaced
	}
	a.player = nil
	a.savePosition(p)
	if err != nil && !p.stopped {
		a.status = "mpv: " + err.Error()
		if p.saved() {
			a.status = "The saved copy did not play, try again to stream it"
			a.report(a.videos.remove(p.current().ID))
		}
	}
}

// rest returns the videos that p has not played yet. The first one is that it is
// playing, to be continued from there.
func (p *playback) rest() []video {
	videos := slices.Clone(p.videos[min(p.progress.index, len(p.videos)-1):])
	if p.progress.started {
		videos[0].Position = p.progress.position
	}
	return videos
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

func (a *app) stopPlayback() { a.player.stop() }

// controlled returns what keys control, which is nil if nothing is playing or it
// cannot be controlled.
func (a *app) controlled() *playback {
	if a.player != nil && a.player.conn != nil {
		return a.player
	}
	return nil
}
