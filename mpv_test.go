package main

import (
	"strings"
	"testing"
)

func TestFirstLogError(t *testing.T) {
	const log = `[   0.004][v][cplayer] Command line options: '--vo=tct'
[   0.500][i][e][odd] not an error
[   3.120][e][ytdl_hook] ERROR: [youtube] AAAAAAAAAAA: This video is unavailable
[   3.121][f][cplayer] Failed to recognize file format.
`
	const want = "[ytdl_hook] ERROR: [youtube] AAAAAAAAAAA: This video is unavailable"
	if got := firstLogError(strings.NewReader(log)); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	if got := firstLogError(strings.NewReader("[   0.004][v][cplayer] fine\n")); got != "" {
		t.Errorf("got %q without errors", got)
	}
}
