package main

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"
)

func (a *app) toggleSubscription(ch channel) {
	sub := a.library.subscription(ch.ID)
	if sub == nil {
		if a.report(a.library.setSubscribed(ch, true)) {
			a.status = "Subscribed to " + ch.Name
			a.showFeed(a.feed)
		}
		return
	}
	old := *sub // with its tags
	if a.report(a.library.setSubscribed(old, false)) {
		a.removed("Unsubscribed from "+old.Name, func() error { return a.library.setSubscribed(old, true) })
		a.showFeed(a.feed) // which keeps the videos in case of an undo
	}
}

// showFeed makes videos the feed and lists those with the chosen tag in the
// chosen order. The selection stays on its video, unless it is at the top.
func (a *app) showFeed(videos []video) {
	l := a.subscriptions
	current, _ := l.current()
	sortFeed(videos, a.feedSort)
	a.feed = videos

	if a.feedTag != "" && !slices.Contains(a.library.tags(), a.feedTag) {
		a.feedTag = "" // no longer in use
	}
	l.name = "Subscriptions"
	l.empty = "No videos to show"
	if len(a.library.Subscriptions) == 0 {
		l.empty = "No videos yet, press s on a video to subscribe to its channel"
	}
	switch {
	case a.feedUntagged:
		l.name += ": untagged"
	case a.feedTag != "":
		l.name += ": " + a.feedTag
	}
	if a.hideWatched {
		l.name += " (unwatched)"
	}
	shown := make(map[string]bool) // by channel ID
	for _, ch := range a.library.Subscriptions {
		switch {
		case a.feedUntagged:
			shown[ch.ID] = len(ch.Tags) == 0
		case a.feedTag != "":
			shown[ch.ID] = slices.Contains(ch.Tags, a.feedTag)
		default:
			shown[ch.ID] = true
		}
	}
	var visible []video
	for _, v := range videos {
		if watched := a.library.watched(v.ID); a.hideWatched && watched != nil && watched.Position == 0 {
			continue
		}
		if shown[v.ChannelID] {
			visible = append(visible, v)
		}
	}
	l.setVideos(visible)
	if l.selected > 0 {
		l.moveTo(slices.IndexFunc(l.visible, func(v video) bool { return v.ID == current.ID }))
	}
}

func (a *app) cycleFeedSort() {
	i := slices.Index(feedOrders, a.feedSort)
	a.feedSort = feedOrders[(i+1)%len(feedOrders)]
	a.showFeed(a.feed)
	a.moveTo(0)
}

func (a *app) toggleHideWatched() {
	a.hideWatched = !a.hideWatched
	a.showFeed(a.feed)
	a.status = "Showing watched videos"
	if a.hideWatched {
		a.status = "Hiding watched videos"
	}
}

func (a *app) saveFeed() {
	// Without a cache the next start only takes longer.
	_ = feedCache{Videos: a.feed, Checks: a.feedChecks}.save(a.cfg.DataPath)
}

// refreshFeed loads the feed because the user asks for it.
func (a *app) refreshFeed() {
	if a.loadFeed(true) == 0 && len(a.library.Subscriptions) > 0 {
		a.status = "Up to date, YouTube updates this every 15 minutes"
	}
}

// loadFeed fetches the latest videos of the subscriptions that are due, and
// returns their number. They replace the previous ones channel by channel.
func (a *app) loadFeed(asked bool) int {
	l := a.subscriptions
	l.abort()
	a.feed = slices.DeleteFunc(a.feed, func(v video) bool { return !a.library.isSubscribed(v.ChannelID) })
	maps.DeleteFunc(a.feedChecks, func(id string, _ feedCheck) bool { return !a.library.isSubscribed(id) })
	cached := feedCache{Videos: a.feed, Checks: a.feedChecks}
	channels := cached.due(a.library.Subscriptions, time.Now(), asked)
	if len(channels) == 0 {
		return 0
	}

	ctx, cancel := context.WithCancel(a.ctx)
	l.loading, l.cancel = true, cancel
	var (
		done    int
		failed  []string
		lastErr error
	)
	update := func(ch channel, videos []video, err error) {
		done++
		l.progress = fmt.Sprintf(" %d of %d channels", done, len(channels))
		a.feedChecks[ch.ID] = feedCheck{At: time.Now().UTC(), Failed: err != nil}
		if err != nil {
			failed = append(failed, ch.Name)
			lastErr = err
			return
		}
		if a.library.isSubscribed(ch.ID) { // still
			keepDates(videos, a.feed)
			a.showFeed(append(withoutChannel(a.feed, ch.ID), videos...))
		}
	}
	finish := func() {
		l.abort()
		a.showFeed(a.feed)
		a.saveFeed()
		switch len(failed) {
		case 0:
		case len(channels):
			a.report(lastErr)
			l.empty = "No subscription can be loaded right now, press r to try again"
		default:
			a.status = fmt.Sprintf("Could not load %d of %d channels: %s", len(failed), len(channels), strings.Join(failed, ", "))
			if errors.Is(lastErr, errRateLimited) {
				a.report(lastErr)
			}
		}
	}
	post := func(f func()) {
		a.post(func() {
			if ctx.Err() == nil { // not superseded
				f()
			}
		})
	}
	go func() {
		a.youtube.feed(ctx, channels, a.cfg.VideosPerChannel, func(ch channel, videos []video, err error) {
			post(func() { update(ch, videos, err) })
		})
		post(finish)
	}()
	return len(channels)
}

func withoutChannel(videos []video, id string) []video {
	return slices.DeleteFunc(videos, func(v video) bool { return v.ChannelID == id })
}
