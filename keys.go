package main

import (
	"slices"

	"github.com/gdamore/tcell/v3"
)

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
