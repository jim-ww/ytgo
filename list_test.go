package main

import "testing"

func TestListPagesAndFilter(t *testing.T) {
	l := &list{}
	l.appendPage(page{videos: []video{{ID: "a", Title: "Go tour"}, {ID: "b", Title: "Rust"}}, next: "2"})
	l.setFilter("GO")
	l.appendPage(page{videos: []video{{ID: "b", Title: "Rust"}, {ID: "c", Title: "Tips", Channel: "Go"}}})

	if ids(l.all) != "abc" {
		t.Errorf("all = %q, want %q", ids(l.all), "abc")
	}
	if ids(l.visible) != "ac" {
		t.Errorf("visible = %q, want %q", ids(l.visible), "ac")
	}

	l.moveTo(5)
	if v, _ := l.current(); v.ID != "c" {
		t.Errorf("current = %q, want %q", v.ID, "c")
	}
	l.setFilter("nothing")
	if _, ok := l.current(); ok {
		t.Error("current video in an empty list")
	}
}

func TestListScroll(t *testing.T) {
	l := &list{}
	l.setVideos(make([]video, 10))
	for _, tt := range []struct{ selected, offset int }{{2, 0}, {3, 1}, {9, 7}, {8, 7}, {0, 0}} {
		l.moveTo(tt.selected)
		l.scroll(3)
		if l.offset != tt.offset {
			t.Errorf("selecting %d: offset = %d, want %d", tt.selected, l.offset, tt.offset)
		}
	}
}

func TestListSelectionAfterRemoval(t *testing.T) {
	for _, tt := range []struct {
		selected   int
		left, want string
	}{
		{2, "abcde", "c"},
		{2, "bcd", "c"},
		{2, "abde", "d"},
		{2, "bde", "d"}, // also some before it
		{2, "ae", "e"},
		{4, "abd", "d"},
		{3, "a", "a"},
		{0, "bc", "b"},
		{3, "", ""},
	} {
		videos := func(ids string) (videos []video) {
			for _, id := range ids {
				videos = append(videos, video{ID: string(id)})
			}
			return videos
		}
		l := &list{}
		l.setVideos(videos("abcde"))
		l.moveTo(tt.selected)
		l.refreshVideos(videos(tt.left))
		if v, _ := l.current(); v.ID != tt.want {
			t.Errorf("selected %d, left %q: current = %q, want %q", tt.selected, tt.left, v.ID, tt.want)
		}
	}
}
