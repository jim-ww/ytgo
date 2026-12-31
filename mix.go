package main

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strings"
)

// A mix is an endless playlist that YouTube makes up from one video. Its ID is
// that of the video after mixPrefix.
const mixPrefix = "RD"

const (
	minUpcoming   = 5  // videos in an endless queue, before it gets more
	mixVideos     = 10 // to add to the queue at a time
	mixSeeds      = 5  // videos to try for a mix, as not all have one
	recentlyHeard = 50 // videos of the history not to add again
)

var errNoMix = errors.New("YouTube has no mix for this, they are mostly for music")

// isMix returns whether a playlist is a mix, which has no page of its own.
func isMix(id string) bool {
	return strings.HasPrefix(id, mixPrefix) && !strings.HasPrefix(id, "RDCLAK")
}

// mix returns some videos of a mix. The token is the ID of the last one so far.
func (y *youtube) mix(ctx context.Context, id, token string) (page, error) {
	req := map[string]any{"playlistId": id}
	if token != "" {
		req["videoId"] = token
	}
	p, err := y.call(ctx, "next", req)
	if errors.Is(err, errUnexpected) {
		return page{}, errNoMix
	}
	if n := len(p.videos); n > 0 && p.videos[n-1].ID != token {
		p.next = p.videos[n-1].ID
	}
	return p, err
}

// moreOfMix returns videos to go on with after those with the given IDs, latest
// first, along with the mix they are from. That is the given one if possible, or
// else one that starts from the videos themselves.
func (y *youtube) moreOfMix(ctx context.Context, id string, after []string, unwanted map[string]bool) ([]video, string, error) {
	type start struct{ mix, token string }
	var starts []start
	if id != "" {
		starts = append(starts, start{id, after[0]}, start{id, ""})
	}
	for _, seed := range after {
		starts = append(starts, start{mixPrefix + seed, ""})
	}
	for _, s := range starts {
		for token, pages := s.token, 0; pages < 2; pages++ {
			p, err := y.mix(ctx, s.mix, token)
			if errors.Is(err, errNoMix) {
				break
			}
			if err != nil {
				return nil, "", err
			}
			if videos := without(p.videos, unwanted); len(videos) > 0 {
				return videos[:min(len(videos), mixVideos)], s.mix, nil
			}
			if token = p.next; token == "" {
				break
			}
		}
	}
	return nil, "", errNoMix
}

// openMix opens the mix that starts from v.
func (a *app) openMix(v video) { a.openOnline(mixPrefix+v.ID, "Mix: "+v.Title, "") }

// toggleEndless lets the queue go on with a mix once it ends, or no longer.
func (a *app) toggleEndless() {
	a.endless = !a.endless
	a.mixID, a.mixFailed = "", ""
	a.status = "The queue stops at its end"
	if a.endless {
		a.status = "The queue goes on with a mix like its last video"
	}
	a.saveQueue()
	a.extendQueue()
}

// extendQueue adds videos of a mix to an endless queue that is about to end. It
// has to be called whenever that may be the case.
func (a *app) extendQueue() {
	all := a.queue.all
	if !a.endless || a.extending || a.mirrored() == nil || len(all) == 0 || len(all) >= maxQueue || len(all)-a.played() >= minUpcoming {
		return
	}
	var after []string
	for _, v := range slices.Backward(all[max(0, len(all)-mixSeeds):]) {
		after = append(after, v.ID)
	}
	if after[0] == a.mixFailed {
		return
	}
	unwanted := idSet(all)
	maps.Copy(unwanted, idSet(a.library.History[:min(len(a.library.History), recentlyHeard)]))
	maps.Copy(unwanted, a.dropped)

	a.extending = true
	mixID, generation := a.mixID, a.generation
	go func() {
		videos, id, err := a.youtube.moreOfMix(a.ctx, mixID, after, unwanted)
		a.post(func() {
			a.extending = false
			switch {
			case generation != a.generation:
				a.extendQueue() // which is another one by now
			case !a.endless:
			case errors.Is(err, errNoMix):
				a.mixFailed = after[0]
				a.status = "Found no mix for the queue to go on with"
			case a.report(err):
				videos = without(without(videos, idSet(a.queue.all)), a.dropped)
				a.mixID = id
				a.appendToQueue(videos)
			}
		})
	}()
}
