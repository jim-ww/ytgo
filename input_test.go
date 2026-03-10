package main

import "testing"

func TestInput(t *testing.T) {
	tests := []struct {
		name   string
		keys   []string
		text   string
		cursor int
	}{
		{"delete word", []string{"ctrl+w"}, "héllo ", 6},
		{"delete before cursor", []string{"alt+left", "ctrl+u"}, "wörld", 0},
		{"delete after cursor", []string{"home", "alt+right", "ctrl+k"}, "héllo", 5},
		{"backspace at start", []string{"home", "backspace"}, "héllo wörld", 0},
		{"delete at end", []string{"delete"}, "héllo wörld", 11},
		{"delete runes", []string{"left", "backspace", "delete"}, "héllo wör", 9},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var in input
			in.insert("héllo wörld")
			for _, key := range tt.keys {
				if !in.handle(key) {
					t.Fatalf("%s is not an editing key", key)
				}
			}
			if in.String() != tt.text || in.cursor != tt.cursor {
				t.Errorf("got %q at %d, want %q at %d", in.String(), in.cursor, tt.text, tt.cursor)
			}
		})
	}
}
