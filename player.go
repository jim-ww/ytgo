package main

func (a *app) setAudioOnly(on bool) {
	if a.library.AudioOnly != on {
		a.report(a.library.update(func() { a.library.AudioOnly = on }))
	}
}

// startQueue makes videos the queue and plays it from the given index on,
// instead of what is playing. If that is the same video, it continues there.
func (a *app) startQueue(cfg config, videos []video, start int) {
	current := videos[start].ID
	loaded := make([]video, len(videos))
	for i, v := range videos {
		loaded[i] = a.withPosition(v)
	}
	if p := a.live(); p != nil && p.video.ID == current && p.progress.started {
		loaded[start].Position = p.progress.position
	}
	cfg.Resume = true // the positions are those wanted
	a.replacePlayer()
	a.queued = current
	a.setQueue(videos)
	a.queue.selectID(current)
	if !a.report(a.library.addHistory(videos[start])) {
		return
	}
	a.refreshLibrary()

	if cfg.TerminalVideo && !a.library.AudioOnly {
		a.playInTerminal(cfg, loaded, start)
		return
	}
	var p *playback
	p, err := startPlayback(cfg, loaded, start, a.library.AudioOnly, func(now progress) {
		a.post(func() { a.progressed(p, now) })
	})
	if !a.report(err) {
		return
	}
	a.player = p
	a.extendQueue()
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

func (a *app) playInTerminal(cfg config, videos []video, start int) {
	if !a.report(a.screen.Suspend()) {
		return
	}
	var seen []progress // to catch up with, as nothing else runs until then
	p, err := startInTerminal(cfg, videos, start, func(now progress) { seen = append(seen, now) })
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

// progressed notes the progress of p, and what it plays next in the queue and the
// history.
func (a *app) progressed(p *playback, now progress) {
	if p != a.player {
		return // replaced
	}
	i := indexOf(a.queue.all, now.id)
	if now.id == p.progress.id || i < 0 {
		p.progress = now
		return
	}
	a.savePosition(p)
	p.progress, p.video = now, a.queue.all[i]
	if v, ok := a.queue.current(); ok && v.ID == a.queued {
		a.queue.selectID(now.id) // follow it
	}
	a.queued = now.id
	a.saveQueue()
	a.extendQueue()
	if a.report(a.library.addHistory(p.video)) {
		a.refreshLibrary()
	}
}

func (a *app) playbackEnded(p *playback, err error) {
	if p != a.player {
		return // replaced
	}
	a.player, a.leaving = nil, false
	a.savePosition(p)
	if err != nil && !p.stopped {
		a.status = "mpv: " + err.Error()
		if p.saved() {
			a.status = "The saved copy did not play, try again to stream it"
			a.report(a.videos.remove(p.video.ID))
		}
	}
}

// savePosition remembers where to resume the video of p.
func (a *app) savePosition(p *playback) {
	if !p.progress.started || p.progress.id != p.video.ID || p.progress.duration == 0 {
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

func (a *app) stopPlayback() { a.player.stop() }

// controlled returns what keys control, which is nil if nothing is playing or it
// cannot be controlled.
func (a *app) controlled() *playback {
	if a.player != nil && a.player.conn != nil {
		return a.player
	}
	return nil
}
