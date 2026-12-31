package main

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/gdamore/tcell/v3"
	"github.com/mattn/go-sixel"
)

const doubleClick = 400 * time.Millisecond

const searchHelp = "Press / to search YouTube"

// app is the user interface. All of its state belongs to the goroutine
// executing run; background work reports back through post.
type app struct {
	cfg     config
	library *library
	youtube *youtube
	images  *imageCache
	thumbs  *thumbnails
	videos  *videoCache

	screen  tcell.Screen
	ctx     context.Context // done when the app exits
	updates chan func()

	search        *list
	subscriptions *list
	playlists     *list // of the playlists themselves, see showPlaylists
	playlist      *list // named like the playlist it shows, or "" if none is open
	history       *list
	online        *list   // the open playlist of YouTube, whose name is "" if there is none
	channel       *list   // nil unless a channel is open
	opened        channel // the one shown in channel
	tab           *list
	previous      *list // tab to return to from channel

	searchKind kind
	query      string // searched for last, "" if that was a link

	recalled int    // position in the past searches, 0 being draft
	draft    string // what was typed before recalling a search

	feed         []video // of all subscriptions, of which their tab shows those with feedTag
	feedTag      string  // empty for all
	feedUntagged bool    // show the channels without tags instead
	hideWatched  bool    // in the feed, those watched to the end
	feedChecks   map[string]feedCheck

	picker   *picker // shown instead of the tab, if any
	typing   bool    // keys go to the input of tab
	pasting  bool
	quitting bool
	status   string // cleared by the next key press
	undo     func() // brings back what was removed last, if anything

	playing []*playback
	preview preview

	tabEnds   []int // columns, as drawn last
	mouseDown bool
	lastClick time.Time
}

func newApp(cfg config, lib *library) *app {
	a := &app{
		cfg:           cfg,
		library:       lib,
		youtube:       newYouTube(cfg),
		updates:       make(chan func()),
		search:        &list{name: "Search", empty: searchHelp},
		playlists:     &list{name: "Playlists"},
		playlist:      &list{},
		online:        &list{},
		subscriptions: &list{},
		hideWatched:   cfg.HideWatched,
		history:       &list{name: "History", empty: "Videos you play show up here"},
	}
	a.thumbs = newThumbnails(cfg)
	a.images = newImageCache(a.thumbs.sixel, a.post)
	a.videos = newVideoCache(cfg)
	a.tab = a.search
	a.refreshLibrary()
	cached := loadFeedCache(cfg.DataPath)
	a.feedChecks = cached.Checks
	a.showFeed(cached.Videos)
	return a
}

// run shows the UI until the user quits or ctx is done.
func (a *app) run(ctx context.Context, query string) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	a.ctx = ctx

	// The terminal has to be queried before tcell starts reading from it.
	a.preview.supported = a.cfg.Thumbnails != "none" && sixel.IsSupported()
	if a.preview.supported {
		// Not being able to clean up is no reason to bother the user.
		go a.thumbs.prune(int64(a.cfg.ThumbCacheMB)<<20, a.library.videoIDs())
	}

	go a.videos.prune()

	screen, err := tcell.NewScreen()
	if err != nil {
		return err
	}
	if err := screen.Init(); err != nil {
		return err
	}
	defer screen.Fini()
	screen.EnableMouse(tcell.MouseButtonEvents)
	screen.EnablePaste()
	screen.SetTitle("ytgo")
	a.screen = screen

	defer a.close()

	if query != "" {
		a.search.input.set(query)
		a.submitSearch()
	} else {
		a.typing = true
	}

	for !a.quitting {
		a.draw()
		select {
		case ev, ok := <-screen.EventQ():
			if !ok {
				return nil
			}
			a.handleEvent(ev)
			// Catch up with fast typing before drawing again.
			for len(screen.EventQ()) > 0 && !a.quitting {
				if ev, ok := <-screen.EventQ(); ok {
					a.handleEvent(ev)
				}
			}
		case update := <-a.updates:
			update()
		case <-a.preview.rest:
			a.preview.rested()
		case <-ctx.Done():
			return nil
		}
	}
	return nil
}

// close saves what is still in progress.
func (a *app) close() {
	for _, p := range a.playing {
		a.savePosition(p)
		p.detach()
	}
	a.stopAudio()
	if a.subscriptions.loading {
		a.saveFeed() // the channels loaded so far
	}
}

// post schedules update to run on the UI goroutine.
func (a *app) post(update func()) {
	select {
	case a.updates <- update:
	case <-a.ctx.Done():
	}
}

func (a *app) handleEvent(ev tcell.Event) {
	switch ev := ev.(type) {
	case *tcell.EventResize:
		a.redraw()
	case *tcell.EventPaste:
		a.pasting = ev.Start()
	case *tcell.EventMouse:
		a.handleMouse(ev)
	case *tcell.EventKey:
		if !ev.Pressed() {
			return
		}
		key := keyName(ev)
		switch {
		case a.pasting:
			if a.picker != nil {
				a.picker.paste(ev)
			} else if a.typing && ev.Key() == tcell.KeyRune {
				a.tab.input.insert(ev.Str())
				a.inputChanged()
			}
		case key == "ctrl+c":
			a.quitting = true
		case key == "ctrl+l":
			a.redraw()
		case a.picker != nil:
			a.status = ""
			a.handlePickerKey(key, ev)
		case a.typing:
			a.status = ""
			a.handleInputKey(key, ev)
		default:
			a.status = ""
			a.handleListKey(key)
		}
	}
}

func (a *app) handleInputKey(key string, ev *tcell.EventKey) {
	switch key {
	case "tab", "right", "ctrl+f", "end", "ctrl+e":
		if search, _ := a.suggestion(); search != "" {
			a.search.input.set(search)
			return
		}
	}
	switch key {
	case "ctrl+t":
		if a.tab == a.search {
			a.cycleSearchKind()
		}
	case "enter":
		if a.tab != a.search {
			a.typing = false
		} else if strings.TrimSpace(a.search.input.String()) != "" {
			a.submitSearch()
		}
	case "esc":
		if a.tab != a.search {
			a.tab.input.set("")
			a.inputChanged()
		}
		a.typing = false
	case "up", "ctrl+p":
		a.recallSearch(1)
	case "down", "ctrl+n":
		if !a.recallSearch(-1) {
			a.typing = false
		}
	case "tab":
		a.typing = false
	default:
		if a.tab.input.edit(key, ev) {
			a.inputChanged()
		}
	}
}

// suggestion returns the latest search that starts with what is typed, and the
// part of it that is missing.
func (a *app) suggestion() (search, rest string) {
	in := &a.search.input
	n := len(in.text)
	if !a.typing || a.tab != a.search || !a.cfg.SearchHistory || n == 0 || in.cursor < n {
		return "", ""
	}
	searches := a.library.Searches
	if i := a.recalled; i > 0 && i <= len(searches) && searches[i-1] == in.String() {
		return "", "" // just recalled, not typed
	}
	for _, s := range searches {
		if r := []rune(s); len(r) > n && strings.EqualFold(string(r[:n]), in.String()) {
			return s, string(r[n:])
		}
	}
	return "", ""
}

// recallSearch replaces the query with one that is step searches older, or
// newer if negative. It returns false if there is nothing to move to.
func (a *app) recallSearch(step int) bool {
	if a.tab != a.search || !a.cfg.SearchHistory {
		return false
	}
	searches := a.library.Searches
	if a.recalled == 0 {
		a.draft = a.search.input.String()
	}
	i := a.recalled + step
	if i == 1 && len(searches) > 0 && searches[0] == a.draft {
		i += step // the draft already shows this one
	}
	if i < 0 || i > len(searches) {
		return false
	}
	a.recalled = i
	if i == 0 {
		a.search.input.set(a.draft)
	} else {
		a.search.input.set(searches[i-1])
	}
	return true
}

// inputChanged filters the list as the user types, except in the search tab,
// where the input is a query to submit.
func (a *app) inputChanged() {
	if a.tab != a.search && a.tab.filter != a.tab.input.String() {
		a.tab.setFilter(a.tab.input.String())
	}
}

func (a *app) toggleWatchLater(v video) {
	if a.library.isSaved(v.ID) {
		a.removeFrom(watchLaterName, v)
		return
	}
	if a.report(a.library.setWatchLater(v, true)) {
		a.status = "Saved to watch later"
	}
	a.refreshLibrary()
}

// remove takes v out of the history or the open playlist.
func (a *app) remove(v video) {
	if a.tab != a.history {
		a.removeFrom(a.playlist.name, v)
		return
	}
	if a.report(a.library.removeHistory(v.ID)) {
		a.removed("Removed from history", func() error { return a.library.restoreHistory(v) })
	}
	a.refreshLibrary()
}

func (a *app) removeFrom(playlist string, v video) {
	i := slices.IndexFunc(*a.library.playlist(playlist), func(other video) bool { return other.ID == v.ID })
	if i < 0 {
		return
	}
	v = (*a.library.playlist(playlist))[i]
	if a.report(a.library.removeFromPlaylist(playlist, v.ID)) {
		a.removed("Removed from "+playlist, func() error { return a.library.insertIntoPlaylist(playlist, i, v) })
	}
	a.refreshLibrary()
}

// removed tells the user about a removal, which restore reverts.
func (a *app) removed(status string, restore func() error) {
	a.status = status + ", press u to undo"
	a.undo = func() {
		a.undo = nil
		if a.report(restore()) {
			a.status = "Undone"
		}
		a.refreshLibrary()
		a.showFeed(a.feed)
	}
}

// refetch loads the title and thumbnail of v anew, and drops the saved copy of
// the video.
func (a *app) refetch(v video) {
	a.status = "Loading " + v.Title + " again…"
	go func() {
		title, author, err := a.youtube.info(a.ctx, v.ID)
		if err == nil && a.cfg.Thumbnails != "none" {
			_, err = a.thumbs.fetch(a.ctx, v)
		}
		a.post(func() {
			if !a.report(err) || !a.report(a.videos.remove(v.ID)) || !a.report(a.library.setInfo(v.ID, title, author)) {
				return
			}
			a.images.forget(v.ID)
			a.preview.thumbnail = thumbnail{}
			a.refreshLibrary()
			a.redraw()
			a.status = "Updated " + title
		})
	}()
}

func (a *app) copyLink(v video) {
	a.screen.SetClipboard([]byte(v.url()))
	a.status = "Copied " + v.url()
}

func (a *app) handleMouse(ev *tcell.EventMouse) {
	pressed := ev.Buttons()&tcell.ButtonPrimary != 0
	clicked := pressed && !a.mouseDown
	a.mouseDown = pressed

	switch {
	case ev.Buttons()&tcell.WheelDown != 0:
		a.scroll(1)
	case ev.Buttons()&tcell.WheelUp != 0:
		a.scroll(-1)
	case clicked && a.picker != nil:
		_, y := ev.Position()
		a.clickPicker(y)
	case clicked:
		x, y := ev.Position()
		a.click(x, y, ev.When())
	}
}

func (a *app) scroll(step int) {
	if a.picker != nil {
		a.picker.move(step)
	} else {
		a.moveTo(a.tab.selected + step)
	}
}

func (a *app) click(x, y int, when time.Time) {
	a.status = ""
	if y == tabRow {
		if i := slices.IndexFunc(a.tabEnds, func(end int) bool { return x < end }); i >= 0 {
			a.chooseTab(i)
		}
		return
	}
	lay := a.layout()
	if y == inputRow {
		a.typing = true
		return
	}
	i := a.tab.offset + (y-listTop)/itemHeight
	if x >= lay.listWidth || y < listTop || y >= listTop+lay.rows*itemHeight || i >= len(a.tab.visible) {
		return
	}
	a.typing = false
	double := i == a.tab.selected && when.Sub(a.lastClick) < doubleClick
	a.lastClick = when
	a.moveTo(i)
	if v, ok := a.tab.current(); ok && double {
		a.lastClick = time.Time{}
		switch {
		case a.tab == a.playlists:
			a.openPlaylist()
		case v.kind != kindVideo:
			a.openFound(v)
		default:
			a.play([]video{v}, false)
		}
	}
}

// report shows err, if any, and returns whether there was none.
func (a *app) report(err error) bool {
	if err != nil {
		a.status = err.Error()
	}
	return err == nil
}

func (a *app) tabs() []*list {
	playlists := a.playlists
	if a.playlist.name != "" {
		playlists = a.playlist
	}
	tabs := []*list{a.search, a.subscriptions, playlists, a.history}
	if a.online.name != "" {
		tabs = append(tabs, a.online)
	}
	if a.channel != nil {
		tabs = append(tabs, a.channel)
	}
	return tabs
}

func (a *app) openTab(l *list) {
	if l == a.playlist && a.playlist.name == "" {
		l = a.playlists // closed since
	}
	if l == a.online && a.online.name == "" {
		l = a.search // the same
	}
	a.tab = l
	a.typing = false
	if l == a.subscriptions && !l.loading {
		a.loadFeed(false)
	}
}

// chooseTab opens a tab, or goes back to all playlists if one is open there.
func (a *app) chooseTab(i int) {
	l := a.tabs()[i]
	if l == a.playlist && l == a.tab {
		a.closePlaylist()
		return
	}
	a.openTab(l)
}

func (a *app) cycleTab(step int) {
	tabs := a.tabs()
	i := slices.Index(tabs, a.tab)
	a.openTab(tabs[(i+step+len(tabs))%len(tabs)])
}

// goBack clears the filter of the current tab or, without one, closes the
// channel or playlist.
func (a *app) goBack() {
	switch {
	case a.tab.filter != "":
		a.tab.input.set("")
		a.tab.setFilter("")
	case a.tab == a.channel:
		a.channel.abort()
		a.channel = nil
		a.openTab(a.previous)
	case a.tab == a.online:
		a.online.abort()
		a.online.name = ""
		a.openTab(a.search)
	case a.tab == a.playlist:
		a.closePlaylist()
	}
}

// refreshLibrary shows changes of the library. The selection stays on its
// video, unless it is at the top.
func (a *app) refreshLibrary() {
	selected := make(map[*list]video)
	for _, l := range []*list{a.playlist, a.history} {
		if v, ok := l.current(); ok && l.selected > 0 {
			selected[l] = v
		}
	}
	a.showPlaylists()
	a.history.setVideos(inOrder(a.library.History, a.library.HistoryOrder))
	for l, v := range selected {
		if i := slices.IndexFunc(l.visible, func(other video) bool { return other.ID == v.ID }); i >= 0 {
			l.moveTo(i)
		}
	}
}

func (a *app) submitSearch() {
	query := strings.TrimSpace(a.search.input.String())
	a.typing = false
	a.recalled = 0
	if a.cfg.SearchHistory {
		a.report(a.library.addSearch(query))
	}
	switch playlist, video := parseLink(query); {
	case playlist != "":
		a.openOnline(playlist, "Playlist", video)
		return
	case video != "":
		a.showVideo(video)
		return
	}
	a.query = query
	a.runSearch()
}

// showVideo makes the given video the only search result.
func (a *app) showVideo(id string) {
	a.query = ""
	a.setSearchKind(kindVideo)
	a.search.error = "This video cannot be loaded, press r to try again"
	a.search.reset(func(ctx context.Context, _ string) (page, error) {
		return a.youtube.video(ctx, id)
	})
	a.loadMore(a.search)
}

func (a *app) runSearch() {
	query, k := a.query, a.searchKind
	a.search.empty = fmt.Sprintf("No %s found for %q", k, query)
	a.search.error = "Search does not work right now, press r to try again. The other tabs still do."
	a.search.reset(func(ctx context.Context, token string) (page, error) {
		return a.youtube.search(ctx, query, k, token)
	})
	a.loadMore(a.search)
}

// openOnline opens a playlist of YouTube at the given video, if any. The name is
// shown until the real one is known.
func (a *app) openOnline(id, name, videoID string) {
	l := a.online
	l.name, l.empty = name, "This playlist is empty"
	l.error = "This playlist cannot be loaded right now, press r to try again"
	l.input.set("")
	l.filter = ""
	l.reset(func(ctx context.Context, token string) (page, error) {
		return a.youtube.playlistVideos(ctx, id, token)
	})
	l.seek = videoID
	a.openTab(l)
	a.loadMore(l)
}

func (a *app) openChannel(ch channel) {
	if a.tab == a.channel && ch.ID == a.opened.ID {
		return
	}
	if ch.ID == "" {
		a.status = "There is no channel to open"
		return
	}
	if a.channel != nil {
		a.channel.abort()
	}
	if a.tab != a.channel {
		a.previous = a.tab
	}
	a.opened = ch
	a.channel = &list{name: ch.Name, empty: "No videos found", error: "This channel cannot be loaded right now, press r to try again"}
	a.channel.reset(func(ctx context.Context, token string) (page, error) {
		return a.youtube.channelVideos(ctx, ch, token)
	})
	a.openTab(a.channel)
	a.loadMore(a.channel)
}

// currentChannel returns the open channel or that of the selected video. It
// reports to the user if the video does not tell.
func (a *app) currentChannel() (channel, bool) {
	if a.tab == a.channel {
		return a.opened, true
	}
	v, ok := a.tab.current()
	if ok && v.ChannelID == "" {
		a.status = "The channel is unknown"
		return channel{}, false
	}
	return v.channel(), ok
}

// moveTo selects a video and fetches the next page when the end gets close.
func (a *app) moveTo(i int) {
	a.tab.moveTo(i)
	if a.tab.selected+a.layout().rows >= len(a.tab.visible) {
		a.loadMore(a.tab)
	}
}

func (a *app) loadMore(l *list) {
	if l.loading || l.fetch == nil {
		return
	}
	ctx, cancel := context.WithCancel(a.ctx)
	l.loading, l.failed, l.cancel = true, false, cancel
	fetch, token := l.fetch, l.next
	go func() {
		p, err := fetch(ctx, token)
		a.post(func() {
			if ctx.Err() != nil {
				return // superseded
			}
			cancel()
			l.loading = false
			if err != nil {
				a.report(err)
				l.failed = true
				if len(l.all) == 0 {
					l.empty = l.error
				}
				return
			}
			if l == a.online && p.title != "" {
				l.name = p.title
			}
			l.appendPage(p)
		})
	}()
}
