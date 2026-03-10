package main

import (
	"slices"
	"unicode"
)

// input is a single line text field.
type input struct {
	text   []rune
	cursor int
}

func (in *input) String() string { return string(in.text) }

func (in *input) set(s string) {
	in.text = []rune(s)
	in.cursor = len(in.text)
}

func (in *input) insert(s string) {
	r := []rune(s)
	in.text = slices.Insert(in.text, in.cursor, r...)
	in.cursor += len(r)
}

// handle applies an editing key and reports whether it was one.
func (in *input) handle(key string) bool {
	switch key {
	case "left", "ctrl+b":
		in.cursor = max(in.cursor-1, 0)
	case "right", "ctrl+f":
		in.cursor = min(in.cursor+1, len(in.text))
	case "home", "ctrl+a":
		in.cursor = 0
	case "end", "ctrl+e":
		in.cursor = len(in.text)
	case "ctrl+left", "alt+left", "alt+b":
		in.cursor = in.wordStart()
	case "ctrl+right", "alt+right", "alt+f":
		in.cursor = in.wordEnd()
	case "backspace":
		in.delete(in.cursor-1, in.cursor)
	case "delete", "ctrl+d":
		in.delete(in.cursor, in.cursor+1)
	case "ctrl+w", "alt+backspace":
		in.delete(in.wordStart(), in.cursor)
	case "alt+d", "alt+delete":
		in.delete(in.cursor, in.wordEnd())
	case "ctrl+u":
		in.delete(0, in.cursor)
	case "ctrl+k":
		in.delete(in.cursor, len(in.text))
	default:
		return false
	}
	return true
}

func (in *input) delete(from, to int) {
	from, to = max(from, 0), min(to, len(in.text))
	in.text = slices.Delete(in.text, from, to)
	in.cursor = from
}

func (in *input) wordStart() int {
	i := in.cursor
	for i > 0 && unicode.IsSpace(in.text[i-1]) {
		i--
	}
	for i > 0 && !unicode.IsSpace(in.text[i-1]) {
		i--
	}
	return i
}

func (in *input) wordEnd() int {
	i := in.cursor
	for i < len(in.text) && unicode.IsSpace(in.text[i]) {
		i++
	}
	for i < len(in.text) && !unicode.IsSpace(in.text[i]) {
		i++
	}
	return i
}
