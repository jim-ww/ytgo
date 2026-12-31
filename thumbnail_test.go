package main

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func TestPruneThumbnails(t *testing.T) {
	thumbs := newThumbnails(config{ThumbDir: filepath.Join(t.TempDir(), "thumbs"), Thumbnails: "saved"})
	if err := thumbs.prune(0, nil); err != nil {
		t.Errorf("without a directory: %v", err)
	}
	now := time.Now()
	for i, name := range []string{testVideo(0).ID, testVideo(1).ID, testVideo(2).ID, "unrelated"} {
		path := filepath.Join(thumbs.dir, name)
		if err := writeFile(path, make([]byte, 10)); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, now, now.Add(time.Duration(i-10)*time.Hour)); err != nil {
			t.Fatal(err)
		}
	}
	if err := thumbs.prune(15, map[string]bool{testVideo(0).ID: true}); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(thumbs.dir)
	if err != nil {
		t.Fatal(err)
	}
	var left []string
	for _, e := range entries {
		left = append(left, e.Name())
	}
	if want := []string{testVideo(0).ID, testVideo(2).ID, "unrelated"}; !slices.Equal(left, want) {
		t.Errorf("left %v, want %v", left, want)
	}

	if _, err := thumbs.load(t.Context(), testVideo(2)); err != nil {
		t.Errorf("saved thumbnail: %v", err)
	}
	if _, err := thumbs.load(t.Context(), testVideo(1)); err != errNotSaved {
		t.Errorf("got %v, want %v", err, errNotSaved)
	}
}
