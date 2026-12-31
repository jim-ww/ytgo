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
