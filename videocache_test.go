package main

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestRecorder(t *testing.T) {
	installFakeMPV(t) // for the check
	v := testVideo(1)
	tests := []struct {
		name     string
		position int
		size     int64
		states   []string
		kept     bool
	}{
		{"all of it", 0, 10, []string{
			`{"cache-end":30,"eof-cached":false,"seekable-ranges":[{"start":0,"end":30}]}`,
			`{"cache-end":100,"eof-cached":true,"seekable-ranges":[{"start":20,"end":100}]}`, // the start got dropped from memory
		}, true},
		{"skipped ahead", 0, 10, []string{
			`{"cache-end":30,"seekable-ranges":[{"start":0,"end":30}]}`,
			`{"cache-end":100,"eof-cached":true,"seekable-ranges":[{"start":0,"end":30},{"start":80,"end":100}]}`,
		}, false},
		{"resumed", 50, 10, []string{`{"cache-end":100,"eof-cached":true,"seekable-ranges":[{"start":50,"end":100}]}`}, false},
		{"too large", 0, 600, []string{`{"cache-end":100,"eof-cached":true,"seekable-ranges":[{"start":0,"end":100}]}`}, false},
		{"stopped", 0, 10, []string{`{"cache-end":30,"seekable-ranges":[{"start":0,"end":30}]}`}, false},
	}
	for _, tt := range tests {
		cache := &videoCache{dir: filepath.Join(t.TempDir(), "videos"), limit: 1000}
		var sent strings.Builder
		r := &recorder{cache: cache, conn: &sent, videos: []video{v}}
		r.start(0, tt.position)
		if r.part != "" {
			if err := os.Truncate(r.part, tt.size); err != nil {
				t.Fatal(err)
			}
		}
		for _, s := range tt.states {
			state, ok := decode[cacheState](json.RawMessage(s))
			if !ok {
				t.Fatalf("cannot decode %s", s)
			}
			r.update(state)
		}
		if r.ending {
			r.finish()
		}
		r.stop()
		for deadline := time.Now().Add(5 * time.Second); tt.kept && cache.find(v.ID, false) == "" && time.Now().Before(deadline); {
			time.Sleep(time.Millisecond)
		}
		entries, _ := os.ReadDir(cache.dir)
		if kept := cache.find(v.ID, true) != ""; kept != tt.kept || len(entries) > 1 || !kept && len(entries) > 0 {
			t.Errorf("%s: kept %v, want %v, files %v, sent %s", tt.name, kept, tt.kept, entries, sent.String())
		}
	}
	off := &recorder{cache: &videoCache{dir: t.TempDir()}, conn: io.Discard, videos: []video{v}}
	if off.start(0, 0); off.part != "" {
		t.Error("records with the cache disabled")
	}
}

func TestPruneVideos(t *testing.T) {
	c := &videoCache{dir: t.TempDir(), limit: 25}
	a, b, d := testVideo(1).ID, testVideo(2).ID, testVideo(3).ID
	for name, hours := range map[string]int{
		a + ".mkv": 3, b + ".mkv": 2, d + ".audio.mkv": 1, "holiday.mkv": 99, a + ".12" + partSuffix: 30,
	} {
		path := filepath.Join(c.dir, name)
		if err := writeFile(path, make([]byte, 10)); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, time.Time{}, time.Now().Add(-time.Duration(hours)*time.Hour)); err != nil {
			t.Fatal(err)
		}
	}
	if err := c.prune(); err != nil {
		t.Fatal(err)
	}
	var left []string
	entries, _ := os.ReadDir(c.dir)
	for _, e := range entries {
		left = append(left, e.Name())
	}
	if got, want := strings.Join(left, " "), b+".mkv "+d+".audio.mkv holiday.mkv"; got != want {
		t.Errorf("left %s, want %s", got, want)
	}
	if c.find(d, false) != "" || c.find(d, true) == "" || c.find(b, true) == "" {
		t.Error("audio must only be used for audio, and videos for both")
	}
}
