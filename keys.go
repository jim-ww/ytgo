package main

import (
	"slices"

	"github.com/gdamore/tcell/v3"
)

// binding is what a key does while the list has the focus.
type binding struct {
	keys   []string // as named by keyName
	label  string   // to show for keys, if not the first one
	help   string
	hint   string // for the bottom of the screen, if it should be there
	off    bool   // whether it does not apply at the moment
	video  bool   // whether it is only for videos
	online bool   // whether it is for anything on YouTube, so not for the list of playlists
	run    func()
}

func (b binding) name() string {
	if b.label != "" {
		return b.label
	}
	return b.keys[0]
}

// inputBindings describes keys of the search field for the help.
var inputBindings = []binding{
	{label: "↑ ↓", help: "go through past searches, in the search field"},
	{label: "tab →", help: "complete a past search, in the search field"},
}

// bindings returns what the keys do, in the order to show them. At most one of
// those that share a key applies at a time.
func (a *app) bindings() []binding {
	rows := a.layout().rows
	move := func(step int) func() { return func() { a.moveTo(a.tab.selected + step) } }
	withVideo := func(f func(video)) func() {
		return func() {
			if v, ok := a.tab.current(); ok {
				f(v)
			}
		}
	}
	withChannel := func(f func(channel)) func() {
		return func() {
			if ch, ok := a.currentChannel(); ok {
				f(ch)
			}
		}
	}
	current, _ := a.tab.current()
	playKeys := []string{"enter", "l", "right"}
	playing := a.controlled()
	if playing == nil {
		playKeys = append(playKeys, " ")
	}
	control := func(command ...any) func() { return func() { playing.control(command...) } }
	notFeed, notPlaylists := a.tab != a.subscriptions, a.tab != a.playlists
	saved := a.tab == a.playlist || a.tab == a.history
	back := ""
	if a.tab == a.playlist || a.tab == a.online || a.tab == a.channel {
		back = "back"
	}
	if len(a.tab.markedVideos()) > 0 {
		back = "unmark"
	}

	playable := a.onPlaylist() || notPlaylists && len(a.tab.visible) > 0 && current.kind == kindVideo
	endless := "" // the hint
	if a.tab == a.queue {
		endless = "endless"
		if a.endless {
			endless = "not endless"
		}
	}
	mode := "audio only"
	if a.library.AudioOnly {
		mode = "with video"
	}

	all := []binding{
		{keys: []string{"enter", "l", "right"}, help: "open playlist, in the list of them", hint: "open", off: notPlaylists, run: a.openPlaylist},
		{keys: []string{"enter", "l", "right"}, help: "open playlist or channel, in search results", hint: "open", off: !notPlaylists || current.kind == kindVideo, run: withVideo(a.openFound)},
		{keys: playKeys, video: true, help: "play now, before the rest of the queue", hint: "play", run: withVideo(func(v video) { a.playNow(v) })},
		{keys: []string{"P"}, help: "play all of the list, or the marked videos, instead of the queue", hint: "play all", off: !playable || a.tab == a.queue, run: a.playAll},
		{keys: []string{"e"}, help: "add to the end of the queue", hint: "add to queue", off: !playable || a.tab == a.queue, run: a.enqueue},
		{keys: []string{"x"}, help: "stop playback", hint: "stop", off: a.player == nil, run: a.stopPlayback},
		{keys: []string{" "}, label: "space", help: "pause playback, or continue", hint: "pause", off: playing == nil, run: control("cycle", "pause")},
		{keys: []string{","}, help: "go back 10 seconds", off: playing == nil, run: control("seek", -10)},
		{keys: []string{"."}, help: "skip 10 seconds", off: playing == nil, run: control("seek", 10)},
		{keys: []string{"<"}, help: "previous video of the queue", off: playing == nil, run: control("playlist-prev")},
		{keys: []string{">"}, help: "next video of the queue", off: playing == nil, run: control("playlist-next")},
		{keys: []string{"-"}, help: "lower the volume", off: playing == nil, run: control("add", "volume", -5)},
		{keys: []string{"+", "="}, help: "raise the volume", off: playing == nil, run: control("add", "volume", 5)},

		{keys: []string{"r"}, help: "try again, after loading failed", hint: "try again", off: !a.tab.failed, run: func() { a.loadMore(a.tab) }},
		{keys: []string{"esc", "backspace", "h", "left"}, help: "clear marks or filter, close channel or playlist", hint: back, run: a.goBack},
		{keys: []string{"u"}, help: "undo removing videos, or replacing the queue", hint: "undo", off: a.undo == nil, run: func() { a.undo() }},
		{keys: []string{"n"}, video: true, help: "open an endless mix of videos like this one, mostly for music", hint: "mix", run: withVideo(a.openMix)},
		{keys: []string{"E"}, help: "let the queue go on with a mix when it ends, or not", hint: endless, run: a.toggleEndless},
		{keys: []string{"J"}, label: "J K", help: "move down or up in the queue", hint: "move", off: a.tab != a.queue, run: func() { a.moveQueued(1) }},
		{keys: []string{"K"}, help: "move up in the queue", off: a.tab != a.queue, run: func() { a.moveQueued(-1) }},
		{keys: []string{"d", "delete"}, help: "remove from history, playlist or queue", hint: "remove", off: !saved && a.tab != a.online && a.tab != a.queue, run: a.remove},
		{keys: []string{"D"}, help: "clear the queue", hint: "clear", off: a.tab != a.queue || len(a.queue.all) == 0, run: a.clearQueue},
		{keys: []string{"C"}, help: "copy a playlist of YouTube to a new one of yours", hint: "copy playlist", off: a.tab != a.online && current.kind != kindPlaylist, run: a.copyOnline},
		{keys: []string{"R"}, help: "rename playlist", hint: "rename", off: a.changeablePlaylist() == "", run: a.renamePlaylist},
		{keys: []string{"D"}, help: "delete playlist", hint: "delete", off: a.changeablePlaylist() == "", run: a.deletePlaylist},
		{keys: []string{"a"}, help: "switch between playing video and audio only", hint: mode, run: a.toggleAudioOnly},
		{keys: []string{"m"}, video: true, help: "mark video, for other keys to apply to all marked ones", hint: "mark", run: a.toggleMark},
		{keys: []string{"M"}, video: true, help: "mark all videos, or none", run: a.toggleAllMarks},

		{keys: []string{"T"}, help: "choose which tag subscriptions show", hint: "tags", off: notFeed, run: a.pickFeedTag},
		{keys: []string{"S"}, help: "sort subscriptions, history or playlist", hint: "sort", off: a.currentOrder() == nil, run: a.pickOrder},
		{keys: []string{"H"}, help: "hide watched videos of subscriptions, or show them", hint: "hide watched", off: notFeed, run: a.toggleHideWatched},
		{keys: []string{"r"}, help: "refresh subscriptions", hint: "refresh", off: notFeed, run: a.refreshFeed},
		{keys: []string{"r"}, help: "load title and thumbnail again, in history and playlists", hint: "reload", off: !saved, run: withVideo(a.refetch)},

		{keys: []string{"/", "i"}, help: "search, or filter outside the search tab", hint: "search", run: func() { a.typing = true }},
		{keys: []string{"f", "ctrl+t"}, help: "search only for videos, playlists or channels, or for everything", hint: "search " + a.searchKind.next().String(), off: a.tab != a.search, run: a.cycleSearchKind},
		{keys: []string{"?"}, help: "show this help", hint: "help", run: a.showHelp},
		{keys: []string{"q"}, help: "quit", hint: "quit", run: func() { a.quitting = true }},
		{keys: []string{"y"}, online: true, help: "copy link", hint: "copy link", run: withVideo(a.copyLink)},
		{keys: []string{"v"}, video: true, help: "play video in another quality, once", hint: "quality", run: withVideo(a.pickQuality)},
		{keys: []string{"w"}, video: true, help: "add to or remove from watch later", hint: "watch later", run: a.toggleWatchLater},
		{keys: []string{"p"}, video: true, help: "add to playlist, or to a new one", hint: "add to playlist", run: a.pickPlaylist},
		{keys: []string{"c"}, online: true, help: "open channel", hint: "channel", run: withVideo(func(v video) { a.openChannel(v.channel()) })},
		{keys: []string{"s"}, online: true, help: "subscribe to channel, or unsubscribe", hint: "subscribe", run: withChannel(a.toggleSubscription)},
		{keys: []string{"t"}, online: true, help: "tag channel", hint: "tag channel", run: withChannel(a.pickTagsFor)},
		{keys: []string{"o"}, help: "open a subscribed channel", hint: "open channel", run: a.pickChannel},

		{keys: []string{"tab"}, label: "tab, 1-7", help: "switch tab", run: func() { a.cycleTab(1) }},
		{keys: []string{"shift+tab"}, help: "previous tab", run: func() { a.cycleTab(-1) }},
		{keys: []string{"down", "j", "ctrl+n"}, label: "j ↓", help: "next video", run: move(1)},
		{keys: []string{"up", "k", "ctrl+p"}, label: "k ↑", help: "previous video", run: move(-1)},
		{keys: []string{"ctrl+d"}, help: "move half a page down", run: move(rows / 2)},
		{keys: []string{"ctrl+u"}, help: "move half a page up", run: move(-rows / 2)},
		{keys: []string{"pgdn", "ctrl+f"}, label: "pgdn ctrl+f", help: "move a page down", run: move(rows)},
		{keys: []string{"pgup", "ctrl+b"}, label: "pgup ctrl+b", help: "move a page up", run: move(-rows)},
		{keys: []string{"g", "home"}, help: "go to first", run: func() { a.moveTo(0) }},
		{keys: []string{"G", "end"}, help: "go to last", run: func() { a.moveTo(len(a.tab.visible) - 1) }},
		{keys: []string{"ctrl+l"}, help: "redraw", run: a.redraw},
	}
	for i, b := range all {
		all[i].off = b.off || !notPlaylists && (b.video || b.online) || b.video && current.kind != kindVideo
	}
	return all
}

func (a *app) handleListKey(key string) {
	if len(key) == 1 && key >= "1" && key <= "9" {
		if i := int(key[0] - '1'); i < len(a.tabs()) {
			a.chooseTab(i)
		}
		return
	}
	for _, b := range a.bindings() {
		if !b.off && slices.Contains(b.keys, key) {
			b.run()
			return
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
