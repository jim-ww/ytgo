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

// app is the user interface. All of its state belongs to the goroutine
// executing run; background work reports back through post.
type app struct {
	cfg     config
	library *library
	youtube *youtube
	images  *imageCache

	screen  tcell.Screen
	ctx     context.Context // done when the app exits
	updates chan func()

	search        *list
	subscriptions *list
	playlist      *list // named like the playlist it shows
	history       *list
	channel       *list   // nil unless a channel is open
	opened        channel // the one shown in channel
	tab           *list
	previous      *list // tab to return to from channel

	recalled int    // position in the past searches, 0 being draft
	draft    string // what was typed before recalling a search

	feed         []video // of all subscriptions, of which their tab shows those with feedTag
	feedTag      string  // empty for all
	feedUntagged bool    // show the channels without tags instead
	feedSort     string
	feedStale    bool // needs loading when its tab is opened

	picker   *picker // shown instead of the tab, if any
	typing   bool    // keys go to the input of tab
	pasting  bool
	quitting bool
	status   string // cleared by the next key press

	playing []*playback
	preview preview

	mouseDown bool
	lastClick time.Time
}

func newApp(cfg config, lib *library) *app {
	a := &app{
		cfg:           cfg,
		library:       lib,
		youtube:       newYouTube(),
		updates:       make(chan func()),
		search:        &list{name: "Search", empty: "Press / to search YouTube"},
		playlist:      &list{name: watchLaterName},
		subscriptions: &list{name: "Subscriptions", empty: "No videos yet, press s on a video to subscribe to its channel"},
		feedSort:      cfg.FeedSort,
		feedStale:     true,
		history:       &list{name: "History", empty: "Videos you play show up here"},
	}
	a.images = newImageCache(newThumbnails(cfg.ThumbDir).sixel, a.post)
	a.tab = a.search
	a.refreshLibrary()
	return a
}

// run shows the UI until the user quits or ctx is done.
func (a *app) run(ctx context.Context, query string) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	a.ctx = ctx

	// The terminal has to be queried before tcell starts reading from it.
	a.preview.supported = sixel.IsSupported()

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

	defer a.stopAudio()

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
		case <-ctx.Done():
			return nil
		}
	}
	return nil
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

func (a *app) handleListKey(key string) {
	l := a.tab
	rows := a.layout().rows

	switch key {
	case "q":
		a.quitting = true
	case "?":
		a.showHelp()
	case "/", "i":
		a.typing = true
	case "esc", "backspace", "h", "left":
		a.goBack()
	case "tab":
		a.cycleTab(1)
	case "shift+tab":
		a.cycleTab(-1)
	case "1", "2", "3", "4", "5":
		if i := int(key[0] - '1'); i < len(a.tabs()) {
			a.openTab(a.tabs()[i])
		}

	case "down", "j", "ctrl+n":
		a.moveTo(l.selected + 1)
	case "up", "k", "ctrl+p":
		a.moveTo(l.selected - 1)
	case "pgdn", "ctrl+f":
		a.moveTo(l.selected + rows)
	case "pgup", "ctrl+b":
		a.moveTo(l.selected - rows)
	case "ctrl+d":
		a.moveTo(l.selected + rows/2)
	case "ctrl+u":
		a.moveTo(l.selected - rows/2)
	case "home", "g":
		a.moveTo(0)
	case "end", "G":
		a.moveTo(len(l.visible) - 1)

	case "x":
		a.stopPlayback()
	case "o":
		if a.tab == a.playlist {
			a.pickPlaylist()
		} else {
			a.pickChannel()
		}
	case "s":
		if ch, ok := a.currentChannel(); ok {
			a.toggleSubscription(ch)
		}
	case "t":
		if ch, ok := a.currentChannel(); ok {
			a.pickTagsFor(ch)
		}
	case "T":
		if a.tab == a.subscriptions {
			a.pickFeedTag()
		}
	case "R":
		if a.tab == a.playlist {
			a.renamePlaylist()
		}
	case "D":
		if a.tab == a.playlist {
			a.deletePlaylist()
		}
	case "r":
		if a.tab == a.subscriptions {
			a.loadFeed()
		}
	case "S":
		if a.tab == a.subscriptions {
			i := slices.Index(feedOrders, a.feedSort)
			a.feedSort = feedOrders[(i+1)%len(feedOrders)]
			a.showFeed(a.feed)
			a.moveTo(0)
		}
	default:
		if v, ok := l.current(); ok {
			a.handleVideoKey(key, v)
		}
	}
}

func (a *app) handleVideoKey(key string, v video) {
	switch key {
	case "enter", " ", "l", "right":
		a.play(v, false)
	case "a":
		a.play(v, true)
	case "w":
		saved := !a.library.isSaved(v.ID)
		if a.report(a.library.setWatchLater(v, saved)) {
			if saved {
				a.status = "Saved to watch later"
			} else {
				a.status = "Removed from watch later"
			}
		}
		a.refreshLibrary()
	case "p":
		a.pickPlaylistFor(v)
	case "d", "delete":
		switch a.tab {
		case a.history:
			a.report(a.library.removeHistory(v.ID))
		case a.playlist:
			a.report(a.library.removeFromPlaylist(a.playlist.name, v.ID))
		}
		a.refreshLibrary()
	case "c":
		a.openChannel(channel{ID: v.ChannelID, Name: v.Channel})
	case "y":
		a.screen.SetClipboard([]byte(v.url()))
		a.status = "Copied " + v.url()
	}
}

func (a *app) handleMouse(ev *tcell.EventMouse) {
	pressed := ev.Buttons()&tcell.ButtonPrimary != 0
	clicked := pressed && !a.mouseDown
	a.mouseDown = pressed

	switch {
	case a.picker != nil: // keyboard only
	case ev.Buttons()&tcell.WheelDown != 0:
		a.moveTo(a.tab.selected + 1)
	case ev.Buttons()&tcell.WheelUp != 0:
		a.moveTo(a.tab.selected - 1)
	case clicked:
		x, y := ev.Position()
		a.click(x, y, ev.When())
	}
}

func (a *app) click(x, y int, when time.Time) {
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
		a.play(v, false)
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
	tabs := []*list{a.search, a.subscriptions, a.playlist, a.history}
	if a.channel != nil {
		tabs = append(tabs, a.channel)
	}
	return tabs
}

func (a *app) openTab(l *list) {
	a.tab = l
	a.typing = false
	if l == a.subscriptions && a.feedStale {
		a.loadFeed()
	}
}

func (a *app) cycleTab(step int) {
	tabs := a.tabs()
	i := slices.Index(tabs, a.tab)
	a.openTab(tabs[(i+step+len(tabs))%len(tabs)])
}

// goBack clears the filter of the current tab or, without one, closes the
// channel.
func (a *app) goBack() {
	switch {
	case a.tab.filter != "":
		a.tab.input.set("")
		a.tab.setFilter("")
	case a.tab == a.channel:
		a.channel.abort()
		a.channel = nil
		a.openTab(a.previous)
	}
}

func (a *app) refreshLibrary() {
	a.showPlaylist(a.playlist.name)
	a.history.setVideos(a.library.History)
}

func (a *app) submitSearch() {
	query := strings.TrimSpace(a.search.input.String())
	a.typing = false
	a.recalled = 0
	if a.cfg.SearchHistory {
		a.report(a.library.addSearch(query))
	}
	a.search.empty = fmt.Sprintf("No videos found for %q", query)
	a.search.reset(func(ctx context.Context, token string) (page, error) {
		return a.youtube.search(ctx, query, token)
	})
	a.loadMore(a.search)
}

func (a *app) openChannel(ch channel) {
	if a.tab == a.channel && ch.ID == a.opened.ID {
		return
	}
	if ch.ID == "" {
		a.status = "This video has no channel to open"
		return
	}
	if a.channel != nil {
		a.channel.abort()
	}
	if a.tab != a.channel {
		a.previous = a.tab
	}
	a.opened = ch
	a.channel = &list{name: ch.Name, empty: "No videos found"}
	a.channel.reset(func(ctx context.Context, token string) (page, error) {
		return a.youtube.channelVideos(ctx, ch, token)
	})
	a.openTab(a.channel)
	a.loadMore(a.channel)
}

// pickChannel offers the subscribed channels to open.
func (a *app) pickChannel() {
	if len(a.library.Subscriptions) == 0 {
		a.status = "No subscriptions yet"
		return
	}
	var choices []choice
	for _, ch := range a.library.Subscriptions {
		choices = append(choices, choice{ch.Name, strings.Join(ch.Tags, ", "), func() { a.openChannel(ch) }})
	}
	slices.SortStableFunc(choices, func(a, b choice) int {
		return strings.Compare(strings.ToLower(a.name), strings.ToLower(b.name))
	})
	a.picker = newPicker("Open channel", choices)
}

// showHelp lists the keys. Choosing one only closes the list.
func (a *app) showHelp() {
	var choices []choice
	for _, k := range helpKeys {
		choices = append(choices, choice{fmt.Sprintf("%-15s", k[0]), k[1], func() {}})
	}
	a.picker = newPicker("Find a key", choices)
}

func (a *app) playlistNames() []string {
	names := []string{watchLaterName}
	for _, p := range a.library.Playlists {
		names = append(names, p.Name)
	}
	return names
}

// pickPlaylist offers the playlists to show in the playlist tab.
func (a *app) pickPlaylist() {
	open := func(name string) {
		a.playlist.input.set("")
		a.playlist.setFilter("")
		a.showPlaylist(name)
	}
	var choices []choice
	for _, name := range a.playlistNames() {
		count := fmt.Sprintf("(%d)", len(*a.library.playlist(name)))
		choices = append(choices, choice{name, count, func() { open(name) }})
	}
	a.picker = newPicker("Open playlist, or type a name for a new one", choices)
	a.picker.createLabel = "New playlist: "
	a.picker.create = func(name string) {
		if a.report(a.library.createPlaylist(name)) {
			open(name)
		}
	}
}

// pickPlaylistFor offers the playlists to add v to, or to remove it from.
func (a *app) pickPlaylistFor(v video) {
	add := func(name string) {
		if a.report(a.library.addToPlaylist(name, v)) {
			a.status = "Added to " + name
		}
		a.refreshLibrary()
	}
	remove := func(name string) {
		if a.report(a.library.removeFromPlaylist(name, v.ID)) {
			a.status = "Removed from " + name
		}
		a.refreshLibrary()
	}
	var choices []choice
	for _, name := range a.playlistNames() {
		c := choice{name, "", func() { add(name) }}
		if slices.ContainsFunc(*a.library.playlist(name), func(other video) bool { return other.ID == v.ID }) {
			c = choice{name, "✓ added, select to remove", func() { remove(name) }}
		}
		choices = append(choices, c)
	}
	a.picker = newPicker("Add to playlist, or type a name for a new one", choices)
	a.picker.createLabel = "New playlist: "
	a.picker.create = add
}

func (a *app) renamePlaylist() {
	name := a.playlist.name
	if name == watchLaterName {
		a.status = "This playlist cannot be renamed"
		return
	}
	a.picker = newPicker("New name", nil)
	a.picker.createLabel = "Rename to: "
	a.picker.create = func(newName string) {
		if a.report(a.library.renamePlaylist(name, newName)) {
			a.showPlaylist(newName)
		}
	}
	a.picker.input.set(name)
	a.picker.filter()
}

func (a *app) deletePlaylist() {
	name := a.playlist.name
	if name == watchLaterName {
		a.status = "This playlist cannot be deleted"
		return
	}
	count := fmt.Sprintf("(%d videos)", len(*a.library.playlist(name)))
	a.picker = newPicker("Delete "+name+"?", []choice{
		{"Keep " + name, "", func() {}},
		{"Delete " + name, count, func() {
			if a.report(a.library.deletePlaylist(name)) {
				a.status = "Deleted " + name
			}
			a.showPlaylist(watchLaterName)
		}},
	})
}

func (a *app) showPlaylist(name string) {
	videos := a.library.playlist(name)
	if videos == nil { // removed by another instance
		name, videos = watchLaterName, &a.library.WatchLater
	}
	a.playlist.name = name
	a.playlist.empty = "This playlist is empty"
	if name == watchLaterName {
		a.playlist.empty = "Nothing saved yet, press w on a video to add it"
	}
	a.playlist.setVideos(*videos)
}

// currentChannel returns the open channel or that of the selected video. It
// reports to the user if the video does not tell.
func (a *app) currentChannel() (channel, bool) {
	if a.tab == a.channel {
		return a.opened, true
	}
	v, ok := a.tab.current()
	if ok && v.ChannelID == "" {
		a.status = "The channel of this video is unknown"
		return channel{}, false
	}
	return channel{ID: v.ChannelID, Name: v.Channel}, ok
}

// pickTagsFor offers the tags to add to ch, or to remove from it.
func (a *app) pickTagsFor(ch channel) {
	title := "Tag " + ch.Name + ", or type a new tag"
	var current []string
	if sub := a.library.subscription(ch.ID); sub != nil {
		current = sub.Tags
	} else {
		title = "Subscribe to " + ch.Name + " with a tag, or type a new one"
	}
	add := func(tag string) {
		isNew := !a.library.isSubscribed(ch.ID)
		if a.report(a.library.addTag(ch, tag)) {
			a.status = "Tagged " + ch.Name + " as " + tag
			if isNew {
				a.status = "Subscribed to " + ch.Name + ", tagged as " + tag
				a.feedStale = true
			}
		}
		a.showFeed(a.feed)
	}
	remove := func(tag string) {
		if a.report(a.library.removeTag(ch.ID, tag)) {
			a.status = ch.Name + " is no longer tagged as " + tag
		}
		a.showFeed(a.feed)
	}
	var choices []choice
	for _, tag := range a.library.tags() {
		c := choice{tag, "", func() { add(tag) }}
		if slices.Contains(current, tag) {
			c = choice{tag, "✓ added, select to remove", func() { remove(tag) }}
		}
		choices = append(choices, c)
	}
	a.picker = newPicker(title, choices)
	a.picker.createLabel = "New tag: "
	a.picker.create = add
}

// pickFeedTag offers the tags to narrow the subscription feed down to.
func (a *app) pickFeedTag() {
	show := func(tag string, untagged bool) func() {
		return func() {
			a.feedTag, a.feedUntagged = tag, untagged
			a.showFeed(a.feed)
			a.moveTo(0)
		}
	}
	channels := make(map[string]int) // by tag
	untagged := 0
	for _, ch := range a.library.Subscriptions {
		for _, tag := range ch.Tags {
			channels[tag]++
		}
		if len(ch.Tags) == 0 {
			untagged++
		}
	}
	count := func(n int) string { return fmt.Sprintf("(%d)", n) }

	choices := []choice{{"All", count(len(a.library.Subscriptions)), show("", false)}}
	for _, tag := range a.library.tags() {
		choices = append(choices, choice{tag, count(channels[tag]), show(tag, false)})
	}
	choices = append(choices, choice{"Untagged", count(untagged), show("", true)})
	a.picker = newPicker("Show channels tagged", choices)
}

func (a *app) toggleSubscription(ch channel) {
	subscribe := !a.library.isSubscribed(ch.ID)
	if !a.report(a.library.setSubscribed(ch, subscribe)) {
		return
	}
	if subscribe {
		a.status = "Subscribed to " + ch.Name
		a.feedStale = true
		return
	}
	a.status = "Unsubscribed from " + ch.Name
	a.showFeed(withoutChannel(a.feed, ch.ID))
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
	if len(a.library.Subscriptions) > 0 {
		l.empty = "No videos to show"
	}
	switch {
	case a.feedUntagged:
		l.name += ": untagged"
	case a.feedTag != "":
		l.name += ": " + a.feedTag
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
		if shown[v.ChannelID] {
			visible = append(visible, v)
		}
	}
	l.setVideos(visible)
	if l.selected > 0 {
		l.moveTo(slices.IndexFunc(l.visible, func(v video) bool { return v.ID == current.ID }))
	}
}

// loadFeed fetches the latest videos of all subscriptions. They replace the
// previous ones channel by channel.
func (a *app) loadFeed() {
	l := a.subscriptions
	l.abort()
	a.feedStale = false
	channels := slices.Clone(a.library.Subscriptions)
	if len(channels) == 0 {
		return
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
		if err != nil {
			failed = append(failed, ch.Name)
			lastErr = err
			return
		}
		if a.library.isSubscribed(ch.ID) { // still
			a.showFeed(append(withoutChannel(a.feed, ch.ID), videos...))
		}
	}
	finish := func() {
		l.abort()
		switch len(failed) {
		case 0:
		case len(channels):
			a.report(lastErr)
			a.feedStale = true
		default:
			a.status = fmt.Sprintf("Could not load %d of %d channels: %s", len(failed), len(channels), strings.Join(failed, ", "))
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
}

func withoutChannel(videos []video, id string) []video {
	return slices.DeleteFunc(videos, func(v video) bool { return v.ChannelID == id })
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
	l.loading, l.cancel = true, cancel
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
				if len(l.all) == 0 {
					l.empty = "Loading failed"
				}
				return
			}
			l.appendPage(p)
		})
	}()
}

func (a *app) play(v video, audioOnly bool) {
	if !a.report(a.library.addHistory(v)) {
		return
	}
	// Playing from the history moves the video to its top.
	a.refreshLibrary()
	if a.tab == a.history {
		a.history.moveTo(slices.IndexFunc(a.history.visible, func(h video) bool { return h.ID == v.ID }))
	}

	if a.cfg.TerminalVideo && !audioOnly {
		a.playInTerminal(v)
		return
	}
	if audioOnly {
		a.stopAudio()
	}
	p, err := startPlayback(a.cfg, v, audioOnly)
	if !a.report(err) {
		return
	}
	a.playing = append(a.playing, p)
	go func() {
		err := p.wait()
		a.post(func() {
			a.playing = slices.DeleteFunc(a.playing, func(other *playback) bool { return other == p })
			if err != nil && !p.stopped {
				a.status = "mpv: " + err.Error()
			}
		})
	}()
}

func (a *app) playInTerminal(v video) {
	if !a.report(a.screen.Suspend()) {
		return
	}
	err := playInTerminal(a.cfg, v)
	if resumeErr := a.screen.Resume(); resumeErr != nil {
		a.report(resumeErr)
		a.quitting = true
		return
	}
	if err != nil {
		a.status = "mpv: " + err.Error()
	}
	a.redraw()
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

var keyNames = map[tcell.Key]string{
	tcell.KeyEnter:     "enter",
	tcell.KeyEsc:       "esc",
	tcell.KeyTab:       "tab",
	tcell.KeyBacktab:   "shift+tab",
	tcell.KeyBackspace: "backspace",
	tcell.KeyDelete:    "delete",
	tcell.KeyUp:        "up",
	tcell.KeyDown:      "down",
	tcell.KeyLeft:      "left",
	tcell.KeyRight:     "right",
	tcell.KeyHome:      "home",
	tcell.KeyEnd:       "end",
	tcell.KeyPgUp:      "pgup",
	tcell.KeyPgDn:      "pgdn",
}

// keyName describes a key press like "j", "ctrl+d" or "shift+tab". Depending
// on the terminal, tcell reports the same key in different ways.
func keyName(ev *tcell.EventKey) string {
	key, mod := ev.Key(), ev.Modifiers()
	name, named := keyNames[key]
	switch {
	case named:
		if key == tcell.KeyTab && mod&tcell.ModShift != 0 {
			return "shift+tab"
		}
	case key >= tcell.KeyCtrlA && key <= tcell.KeyCtrlZ:
		name = string(rune('a' + key - tcell.KeyCtrlA))
		mod |= tcell.ModCtrl
	default:
		name = ev.Str()
	}
	if mod&tcell.ModAlt != 0 {
		name = "alt+" + name
	}
	if mod&tcell.ModCtrl != 0 {
		name = "ctrl+" + name
	}
	return name
}
