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

	search     *list
	watchLater *list
	history    *list
	channel    *list // nil unless a channel is open
	tab        *list
	previous   *list // tab to return to from channel

	recalled int    // position in the past searches, 0 being draft
	draft    string // what was typed before recalling a search

	typing   bool // keys go to the input of tab
	pasting  bool
	help     bool
	quitting bool
	status   string // cleared by the next key press

	playing []*playback
	preview preview

	mouseDown bool
	lastClick time.Time
}

func newApp(cfg config, lib *library) *app {
	a := &app{
		cfg:        cfg,
		library:    lib,
		youtube:    newYouTube(),
		updates:    make(chan func()),
		search:     &list{name: "Search", empty: "Press / to search YouTube"},
		watchLater: &list{name: "Watch later", empty: "Nothing saved yet, press w on a video to add it"},
		history:    &list{name: "History", empty: "Videos you play show up here"},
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
			if a.typing && ev.Key() == tcell.KeyRune {
				a.tab.input.insert(ev.Str())
				a.inputChanged()
			}
		case key == "ctrl+c":
			a.quitting = true
		case key == "ctrl+l":
			a.redraw()
		case a.help:
			a.help = false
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
		if a.tab.input.handle(key) {
			a.inputChanged()
		} else if ev.Key() == tcell.KeyRune && ev.Modifiers()&(tcell.ModCtrl|tcell.ModAlt|tcell.ModMeta) == 0 {
			a.tab.input.insert(ev.Str())
			a.inputChanged()
		}
	}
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
		a.help = true
	case "/", "i":
		a.typing = true
	case "esc", "backspace", "h", "left":
		a.goBack()
	case "tab":
		a.cycleTab(1)
	case "shift+tab":
		a.cycleTab(-1)
	case "1", "2", "3", "4":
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
	case "d", "delete":
		switch a.tab {
		case a.history:
			a.report(a.library.removeHistory(v.ID))
		case a.watchLater:
			a.report(a.library.setWatchLater(v, false))
		}
		a.refreshLibrary()
	case "c":
		a.openChannel(v)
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
	case a.help:
		if clicked {
			a.help = false
		}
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
	tabs := []*list{a.search, a.watchLater, a.history}
	if a.channel != nil {
		tabs = append(tabs, a.channel)
	}
	return tabs
}

func (a *app) openTab(l *list) {
	a.tab = l
	a.typing = false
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
	a.watchLater.setVideos(a.library.WatchLater)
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

func (a *app) openChannel(v video) {
	if a.tab == a.channel {
		return
	}
	if v.ChannelID == "" {
		a.status = "This video has no channel to open"
		return
	}
	if a.channel != nil {
		a.channel.abort()
	}
	a.previous = a.tab
	a.channel = &list{name: v.Channel, empty: "No videos found"}
	a.channel.reset(func(ctx context.Context, token string) (page, error) {
		return a.youtube.channelVideos(ctx, v.ChannelID, v.Channel, token)
	})
	a.openTab(a.channel)
	a.loadMore(a.channel)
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
	p, err := startPlayback(v, audioOnly)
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
	err := playInTerminal(v)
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
