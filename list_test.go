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
