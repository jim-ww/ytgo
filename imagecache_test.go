package main

import (
	"context"
	"errors"
	"image"
	"testing"
	"testing/synctest"
)

func TestImageCache(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		updates := make(chan func(), 10)
		release := make(chan struct{})
		c := newImageCache(func(ctx context.Context, v video, _, _ int) ([]byte, error) {
			select {
			case <-release:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
			if v.ID == "bad" {
				return nil, errors.New("failed")
			}
			return []byte(v.ID), nil
		}, func(f func()) { updates <- f })
		update := func() {
			synctest.Wait()
			for len(updates) > 0 {
				(<-updates)()
			}
		}
		isLoading := func(id string) bool { return c.loading[imageKey{id, 1, 1}] != nil }

		c.want(t.Context(), []video{{ID: "a"}, {ID: "bad"}, {ID: "c"}, {ID: "d"}, {ID: "e"}}, 1, 1)
		if len(c.loading) != maxLoading || isLoading("e") {
			t.Errorf("loading %v, want the first %d", c.loading, maxLoading)
		}

		wanted := []video{{ID: "a"}, {ID: "bad"}}
		c.want(t.Context(), wanted, 1, 1)
		if len(c.loading) != 2 || !isLoading("a") || !isLoading("bad") {
			t.Errorf("loading %v, want only a and bad", c.loading)
		}

		close(release)
		update()
		if got := string(c.get(imageKey{"a", 1, 1})); got != "a" {
			t.Errorf("image a = %q", got)
		}
		if c.get(imageKey{"c", 1, 1}) != nil {
			t.Error("kept an image that is not wanted")
		}

		c.want(t.Context(), wanted, 1, 1)
		if len(c.loading) != 0 {
			t.Errorf("loading %v again", c.loading)
		}
		c.retry(imageKey{"bad", 1, 1})
		c.want(t.Context(), wanted, 1, 1)
		if len(c.loading) != 1 || !isLoading("bad") {
			t.Errorf("loading %v, want a retry of bad", c.loading)
		}
		update()
	})
}

func TestImageCacheLimit(t *testing.T) {
	c := newImageCache(nil, nil)
	for i := range maxImages + 1 {
		c.add(imageKey{width: i}, []byte{1})
	}
	if len(c.images) != maxImages || c.get(imageKey{width: 0}) != nil {
		t.Errorf("kept %d images, want the newest %d", len(c.images), maxImages)
	}
}

func TestCrop(t *testing.T) {
	for _, tt := range []struct{ src, want image.Rectangle }{
		{image.Rect(0, 0, 320, 180), image.Rect(0, 0, 320, 180)},
		{image.Rect(0, 0, 480, 360), image.Rect(0, 45, 480, 315)},
		{image.Rect(0, 0, 400, 180), image.Rect(40, 0, 360, 180)},
	} {
		if got := crop(tt.src, 160, 90); got != tt.want {
			t.Errorf("crop(%v) = %v, want %v", tt.src, got, tt.want)
		}
	}
}
