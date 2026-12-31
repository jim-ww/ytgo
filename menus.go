package main

import (
	"fmt"
	"slices"
	"strings"
)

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

// pickQuality offers the qualities to play v in, this one time.
func (a *app) pickQuality(v video) {
	const highest = 4320 // that YouTube has
	var choices []choice
	for _, height := range []int{highest, 2160, 1440, 1080, 720, 480, 360} {
		name, detail := fmt.Sprintf("%dp", height), ""
		if height == highest {
			name = "Best"
		}
		if height == a.cfg.MaxHeight {
			detail = "(max_height)"
		}
		choices = append(choices, choice{name, detail, func() { a.playInQuality(v, height) }})
	}
	a.picker = newPicker("Play once in at most", choices)
}

// showHelp lists the keys. Choosing one only closes the list.
func (a *app) showHelp() {
	var choices []choice
	for _, k := range append(a.bindings(), inputBindings...) {
		choices = append(choices, choice{fmt.Sprintf("%-15s", k.name()), k.help, func() {}})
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
		a.removeFrom(name, v)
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
