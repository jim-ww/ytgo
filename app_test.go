package main

import (
	"path/filepath"
	"testing"
)

func TestRecallSearch(t *testing.T) {
	lib, err := openLibrary(filepath.Join(t.TempDir(), "data.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{"b", "a", "b", "c"} { // leaves c, b, a
		if err := lib.addSearch(q); err != nil {
			t.Fatal(err)
		}
	}

	type move struct {
		step int
		ok   bool
		text string
	}
	tests := []struct {
		name  string
		typed string
		moves []move
	}{
		{"there and back", "new", []move{
			{1, true, "c"}, {1, true, "b"}, {1, true, "a"}, {1, false, "a"},
			{-1, true, "b"}, {-1, true, "c"}, {-1, true, "new"}, {-1, false, "new"},
		}},
		{"skips the search already shown", "c", []move{
			{1, true, "b"}, {-1, true, "c"}, {-1, false, "c"},
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			a := newApp(config{SearchHistory: true}, lib)
			a.search.input.set(tt.typed)
			for i, m := range tt.moves {
				ok := a.recallSearch(m.step)
				if got := a.search.input.String(); ok != m.ok || got != m.text {
					t.Fatalf("move %d: got %v %q, want %v %q", i, ok, got, m.ok, m.text)
				}
			}
		})
	}

	a := newApp(config{SearchHistory: false}, lib)
	if a.recallSearch(1) {
		t.Error("recalled a search with the history disabled")
	}
}

func TestFeedTags(t *testing.T) {
	lib, err := openLibrary(filepath.Join(t.TempDir(), "data.json"))
	if err != nil {
		t.Fatal(err)
	}
	x, y, z := channel{ID: "X", Name: "x"}, channel{ID: "Y", Name: "y"}, channel{ID: "Z", Name: "z"}
	for _, err := range []error{
		lib.addTag(x, "tech"), // subscribes as well
		lib.addTag(x, "news"),
		lib.addTag(y, "news"),
		lib.addTag(y, "news"),
		lib.setSubscribed(z, true),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	a := newApp(config{FeedSort: "newest"}, lib)
	a.showFeed([]video{{ID: "1", ChannelID: "X"}, {ID: "2", ChannelID: "Y"}, {ID: "3", ChannelID: "Z"}})

	check := func(want, name string) {
		t.Helper()
		if got := ids(a.subscriptions.visible); got != want || a.subscriptions.name != name {
			t.Errorf("%s shows %q, want %s with %q", a.subscriptions.name, got, name, want)
		}
	}
	check("123", "Subscriptions")
	a.feedTag = "news"
	a.showFeed(a.feed)
	check("12", "Subscriptions: news")
	a.feedTag = "tech"
	a.showFeed(a.feed)
	check("1", "Subscriptions: tech")

	// Without channels left, the tag is gone.
	if err := lib.removeTag("X", "tech"); err != nil {
		t.Fatal(err)
	}
	a.showFeed(a.feed)
	check("123", "Subscriptions")

	a.feedUntagged = true
	a.showFeed(a.feed)
	check("3", "Subscriptions: untagged")
}
