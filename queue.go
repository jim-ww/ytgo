package main

import (
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// The queue is the list a.queue. An mpv that is playing has the same entries in
// the same order, so every change goes to both. Each video is in it only once,
// for its ID to tell which one mpv is at.

// savedQueue is the queue as it is kept on the disk.
type savedQueue struct {
	Videos  []video `json:"videos"`
	Current string  `json:"current"` // ID of the one played last
	Endless bool    `json:"endless,omitempty"`
	Mix     string  `json:"mix,omitempty"` // that an endless one goes on with
}

func queuePath(dataPath string) string {
	return strings.TrimSuffix(dataPath, filepath.Ext(dataPath)) + ".queue.json"
}

// loadQueue brings back the queue of the last time. Without a usable one, it
// starts empty.
func (a *app) loadQueue() {
	var saved savedQueue
	data, err := os.ReadFile(queuePath(a.cfg.DataPath))
	if err != nil || json.Unmarshal(data, &saved) != nil {
		return
	}
	var p page
	for _, v := range saved.Videos {
		p.addVideo(v)
	}
	a.queued, a.endless, a.mixID = saved.Current, saved.Endless, saved.Mix
	a.queue.setVideos(appendNew(nil, p.videos))
	a.queue.selectID(a.queued)
}

func (a *app) setQueue(videos []video) {
	a.queue.replaceVideos(videos)
	a.saveQueue()
}

func (a *app) saveQueue() {
	data, err := json.Marshal(savedQueue{a.queue.all, a.queued, a.endless, a.mixID})
	if err == nil {
		err = writeFile(queuePath(a.cfg.DataPath), data)
	}
	a.report(err)
}

func indexOf(videos []video, id string) int {
	return slices.IndexFunc(videos, func(v video) bool { return v.ID == id })
}

// played returns how many videos of the queue are behind, including the current
// one.
func (a *app) played() int { return indexOf(a.queue.all, a.queued) + 1 }

// mirrored returns the player if it takes changes of the queue.
func (a *app) mirrored() *playback {
	if p := a.live(); p != nil && p.conn != nil {
		return p
	}
	return nil
}

// live returns the player, unless it is about to stop.
func (a *app) live() *playback {
	if a.player != nil && !a.player.stopped {
		return a.player
	}
	return nil
}

// withPosition returns v with where to start it.
func (a *app) withPosition(v video) video {
	v.Position = 0
	if watched := a.library.watched(v.ID); watched != nil && a.cfg.Resume {
		v.Position = watched.Position
	}
	return v
}

// insert puts v at position i of the queue, which must not have it.
func (a *app) insert(v video, i int) {
	if p := a.mirrored(); p != nil {
		p.insert(a.withPosition(v), i, len(a.queue.all))
	}
	a.queue.replaceVideos(slices.Insert(slices.Clone(a.queue.all), i, v))
}

// takeOut removes videos from the queue and returns what putBackQueued needs.
func (a *app) takeOut(videos []video) []placed {
	removed := find(a.queue.all, idSet(videos))
	for _, r := range slices.Backward(removed) {
		if p := a.mirrored(); p != nil {
			p.control("playlist-remove", r.index)
		}
		if r.video.ID == a.queued { // those before it are still behind
			a.queued = ""
			if r.index > 0 {
				a.queued = a.queue.all[r.index-1].ID
			}
		}
		a.queue.all = slices.Delete(slices.Clone(a.queue.all), r.index, r.index+1)
	}
	a.queue.replaceVideos(a.queue.all)
	return removed
}

func (a *app) putBackQueued(removed []placed) {
	a.takeOut(videosOf(removed)) // if added again
	for _, r := range removed {
		a.insert(r.video, min(r.index, len(a.queue.all)))
	}
	a.saveQueue()
}

func videosOf(entries []placed) []video {
	videos := make([]video, len(entries))
	for i, e := range entries {
		videos[i] = e.video
	}
	return videos
}

// playNow plays v, and after it what is left of the queue.
func (a *app) playNow(v video) {
	p := a.mirrored()
	switch {
	case p != nil && p.video.ID == v.ID:
		p.control("set_property", "pause", false)
	case p != nil && !p.once:
		i := indexOf(a.queue.all, v.ID)
		a.takeOut([]video{v}) // to load it with the latest position
		if a.tab != a.queue || i < 0 {
			i = a.played()
		}
		a.insert(v, i)
		p.control("playlist-play-index", i)
		p.control("set_property", "pause", false)
		a.saveQueue()
		a.extendQueue()
	case a.tab == a.queue:
		a.startQueue(a.cfg, a.queue.all, indexOf(a.queue.all, v.ID))
	default:
		videos, i := a.queueWith(v)
		a.startQueue(a.cfg, videos, i)
	}
}

// queueWith returns the queue with v as the next video, and its index. If
// nothing is playing, that is without what was played before.
func (a *app) queueWith(v video) ([]video, int) {
	played, ids := a.played(), idSet([]video{v})
	before, after := without(a.queue.all[:played], ids), without(a.queue.all[played:], ids)
	if a.live() == nil {
		before = nil
	}
	return slices.Concat(before, []video{v}, after), len(before)
}

// playInQuality plays v in at most the given height, whatever the config says.
func (a *app) playInQuality(v video, height int) {
	cfg := a.cfg
	cfg.MaxHeight = height
	// A saved copy may have another quality, and this one is not to replace it.
	cfg.VideoCacheMB = 0
	a.setAudioOnly(false)
	videos, i := a.queue.all, indexOf(a.queue.all, v.ID)
	if p := a.live(); a.tab != a.queue && (p == nil || p.video.ID != v.ID) || i < 0 {
		videos, i = a.queueWith(v)
	}
	a.startQueue(cfg, videos, i)
	if a.player != nil {
		a.player.once = true
	}
}

// toggleAudioOnly switches between playing videos and only their audio, also for
// what is playing.
func (a *app) toggleAudioOnly() {
	a.setAudioOnly(!a.library.AudioOnly)
	if p := a.live(); p != nil {
		if i := indexOf(a.queue.all, p.video.ID); i >= 0 {
			a.startQueue(a.cfg, a.queue.all, i)
		}
	}
}

// newQueue prepares for another queue.
func (a *app) newQueue(endless bool, mixID string) {
	a.endless, a.mixID, a.mixFailed = endless, mixID, ""
	a.dropped = nil
	a.generation++
}

// playAll replaces the queue with the marked videos, with those of the selected
// playlist, or with all in the list, starting at the selected one.
func (a *app) playAll() {
	l := a.tab
	mix := "" // to go on with
	play := func(videos []video, start int) {
		if len(videos) == 0 {
			a.status = "There is nothing to play"
			return
		}
		old, queued, playing := a.queue.all, a.queued, a.live() != nil
		endless, mixID := a.endless, a.mixID
		lost := len(old) > a.played() // something that was not played yet
		if over := len(videos) - maxQueue; over > 0 {
			skip := min(start, over)
			videos, start = videos[skip:skip+maxQueue], start-skip
		}
		a.newQueue(mix != "", mix)
		if mix != "" && l == a.online {
			a.dropped = maps.Clone(l.hidden)
		}
		a.startQueue(a.cfg, slices.Clone(videos), start)
		if !lost || a.status != "" {
			return
		}
		a.removed("Replaced the queue", func() error {
			a.newQueue(endless, mixID)
			if i := indexOf(old, queued); playing && i >= 0 {
				a.startQueue(a.cfg, old, i)
				return nil
			}
			a.replacePlayer()
			a.queued = queued
			a.setQueue(old)
			return nil
		})
	}
	fromSelected := func() {
		v, _ := l.current()
		videos := onlyVideos(l.visible)
		play(videos, max(0, indexOf(videos, v.ID)))
	}
	switch {
	case len(l.markedVideos()) > 0:
		videos := l.markedVideos()
		l.marked = nil
		play(videos, 0)
	case a.onPlaylist():
		if v, _ := l.current(); isMix(v.ID) && v.kind == kindPlaylist {
			mix = v.ID
		}
		a.playlistVideos(func(videos []video) { play(videos, 0) })
	case l == a.online && l.fetch != nil:
		a.status, mix = "Loading the rest of "+l.name+"…", l.mix
		a.complete(l, func() {
			a.status = ""
			fromSelected()
		})
	default:
		fromSelected()
	}
}

// onPlaylist returns whether the selected entry is a playlist, of either kind.
func (a *app) onPlaylist() bool {
	v, _ := a.tab.current()
	return a.tab == a.playlists && a.selectedPlaylist() != "" || v.kind == kindPlaylist
}

// playlistVideos calls f with the videos of the selected playlist, once they are
// loaded.
func (a *app) playlistVideos(f func([]video)) {
	if name := a.selectedPlaylist(); name != "" {
		f(inOrder(*a.library.playlist(name), *a.library.playlistOrder(name)))
		return
	}
	l, name := a.selectedOnline()
	a.status = "Loading " + name + "…"
	a.complete(l, func() {
		a.status = ""
		f(l.all)
	})
}

// enqueue adds the targets to the end of the queue, or the videos of the
// selected playlist.
func (a *app) enqueue() {
	if a.onPlaylist() {
		a.playlistVideos(a.addToQueue)
		return
	}
	a.addToQueue(a.targets())
	a.tab.marked = nil
}

func (a *app) addToQueue(videos []video) {
	if a.live() == nil && a.played() == len(a.queue.all) {
		a.queued = "" // done with all of them, so this is a new one
		a.queue.setVideos(nil)
	}
	next := a.queue.all[a.played():]
	videos = without(videos, idSet(next)) // while those played before come again
	if p := a.live(); p != nil {
		videos = without(videos, map[string]bool{p.video.ID: true})
	}
	if len(videos) == 0 {
		a.status = "Already in the queue"
		return
	}
	a.takeOut(videos)
	videos = videos[:max(0, min(len(videos), maxQueue-len(a.queue.all)))]
	if len(videos) == 0 {
		a.status = "The queue is full"
		return
	}
	a.appendToQueue(videos)
	a.status = "Added" + some(videos) + " to the queue"
	if a.live() != nil && a.mirrored() == nil {
		a.status += ", for the next time you play something"
	}
}

// appendToQueue adds videos that are not in the queue yet.
func (a *app) appendToQueue(videos []video) {
	if p := a.mirrored(); p != nil {
		for i, v := range videos {
			n := len(a.queue.all) + i
			p.insert(a.withPosition(v), n, n)
		}
	}
	a.setQueue(slices.Concat(a.queue.all, videos))
}

func (a *app) removeFromQueue(videos []video) {
	removed := a.takeOut(videos)
	a.queue.marked = nil
	if a.dropped == nil {
		a.dropped = make(map[string]bool)
	}
	maps.Copy(a.dropped, idSet(videos))
	a.saveQueue()
	a.extendQueue()
	a.removed("Removed"+some(videos)+" from the queue", func() error {
		a.putBackQueued(removed)
		return nil
	})
}

// clearQueue empties the queue, except for what is playing. It is then no longer
// endless, or it would fill up again.
func (a *app) clearQueue() {
	videos := a.queue.all
	if p := a.live(); p != nil {
		videos = without(videos, map[string]bool{p.video.ID: true})
	}
	if len(videos) == 0 {
		return
	}
	endless, mixID := a.endless, a.mixID
	a.newQueue(false, "")
	queued, removed := a.queued, a.takeOut(videos)
	a.queue.marked = nil
	a.saveQueue()
	a.removed("Cleared the queue", func() error {
		a.newQueue(endless, mixID)
		a.putBackQueued(removed)
		if a.live() == nil {
			a.queued = queued
			a.saveQueue()
		}
		return nil
	})
}

// moveQueued moves the selected video of the queue by step.
func (a *app) moveQueued(step int) {
	l := a.queue
	if l.filter != "" {
		a.status = "Clear the filter to move videos"
		return
	}
	i := l.selected
	j := i + step
	if j < 0 || j >= len(l.all) {
		return
	}
	if p := a.mirrored(); p != nil {
		to := j
		if step > 0 {
			to++ // mpv puts it before the one that is there
		}
		p.control("playlist-move", i, to)
	}
	videos := slices.Clone(l.all)
	videos[i], videos[j] = videos[j], videos[i]
	a.setQueue(videos)
}
