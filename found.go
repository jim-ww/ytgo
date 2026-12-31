package main

import (
	"context"
	"errors"
	"slices"
	"strings"
)

// kind is what an entry of a list is.
type kind int

const (
	kindVideo kind = iota
	kindPlaylist
	kindChannel
	kindAny // only to search for
)

// kinds holds for each kind its plural and the opaque filter that makes the API
// search only for it, if any.
var kinds = [...]struct{ name, params string }{
	kindVideo:    {"videos", "EgIQAQ=="},
	kindPlaylist: {"playlists", "EgIQAw=="},
	kindChannel:  {"channels", "EgIQAg=="},
	kindAny:      {"everything", ""},
}

func (k kind) String() string { return kinds[k].name }

// next returns the kind after k, starting over after the last one.
func (k kind) next() kind { return (k + 1) % kind(len(kinds)) }

// label names what v is, unless it is a video.
func (v video) label() string {
	switch {
	case v.kind == kindPlaylist && isMix(v.ID):
		return "Mix"
	case v.kind == kindPlaylist:
		return "Playlist"
	case v.kind == kindChannel:
		return "Channel"
	}
	return ""
}

// onlyVideos returns videos without entries of other kinds.
func onlyVideos(videos []video) []video {
	return slices.DeleteFunc(slices.Clone(videos), func(v video) bool { return v.kind != kindVideo })
}

// hasValidID returns whether the ID of v is well-formed.
func (v video) hasValidID() bool {
	switch v.kind {
	case kindPlaylist:
		return playlistID.MatchString(v.ID)
	case kindChannel:
		return channelID.MatchString(v.ID)
	}
	return videoID.MatchString(v.ID)
}

func (v video) url() string {
	switch v.kind {
	case kindPlaylist:
		return youtubeURL + "/playlist?list=" + v.ID
	case kindChannel:
		return youtubeURL + "/channel/" + v.ID
	}
	return youtubeURL + "/watch?v=" + v.ID
}

// channel returns the channel that v is from, or that it is.
func (v video) channel() channel {
	if v.kind == kindChannel {
		return channel{ID: v.ID, Name: v.Title}
	}
	return channel{ID: v.ChannelID, Name: v.Channel}
}

// cycleSearchKind searches for the next kind, with the same query if there has
// been one.
func (a *app) cycleSearchKind() {
	a.setSearchKind(a.searchKind.next())
	if a.query != "" {
		a.runSearch()
	} else {
		a.search.empty = searchHelp
		a.search.reset(nil)
	}
}

func (a *app) setSearchKind(k kind) {
	a.searchKind = k
	a.search.name = "Search"
	if k != kindAny {
		a.search.name += ": " + k.String()
	}
}

// lookUpChannel opens the channel with the given path, see parseChannel. If there
// is none, it searches for channels with that name.
func (a *app) lookUpChannel(path string) {
	name := path[strings.LastIndex(path, "/")+1:]
	a.status = "Looking for " + name + "…"
	ctx, cancel := context.WithCancel(a.ctx)
	a.cancelLookup = cancel
	go func() {
		ch, err := a.youtube.channel(ctx, path)
		a.post(func() {
			if ctx.Err() != nil {
				return // superseded
			}
			cancel()
			a.status = ""
			switch {
			case errors.Is(err, errNotFound):
				a.status = "There is no channel " + name + ", these are similar"
				a.setSearchKind(kindChannel)
				a.query = strings.TrimPrefix(name, "@")
				a.runSearch()
				a.openTab(a.search)
			case a.report(err):
				a.openChannel(ch)
			}
		})
	}()
}

// openFound opens a playlist or channel that was searched for.
func (a *app) openFound(v video) {
	if v.kind == kindChannel {
		a.openChannel(v.channel())
	} else {
		a.openOnline(v.ID, v.Title, "")
	}
}
