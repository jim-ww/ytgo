package main

// kind is what an entry of a list is.
type kind int

const (
	kindVideo kind = iota
	kindPlaylist
	kindChannel
)

// kinds holds for each kind its plural and the opaque filter that makes the API
// search only for it.
var kinds = [...]struct{ name, params string }{
	kindVideo:    {"videos", "EgIQAQ=="},
	kindPlaylist: {"playlists", "EgIQAw=="},
	kindChannel:  {"channels", "EgIQAg=="},
}

func (k kind) String() string { return kinds[k].name }

// next returns the kind after k, starting over after the last one.
func (k kind) next() kind { return (k + 1) % kind(len(kinds)) }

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
	if k != kindVideo {
		a.search.name += ": " + k.String()
	}
}

// openFound opens a playlist or channel that was searched for.
func (a *app) openFound(v video) {
	if v.kind == kindChannel {
		a.openChannel(v.channel())
	} else {
		a.openOnline(v.ID, v.Title, "")
	}
}
