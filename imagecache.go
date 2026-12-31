package main

import (
	"context"
	"slices"
)

const (
	maxImages  = 64 // a few hundred kilobytes each
	maxLoading = 4
)

type imageKey struct {
	id            string
	width, height int // in pixels
}

// newImageKey returns the key for the thumbnail of v in the given height. Those
// of channels are square.
func newImageKey(v video, height int) imageKey {
	if v.kind == kindChannel {
		return imageKey{v.ID, height, height}
	}
	return imageKey{v.ID, height * 16 / 9, height}
}

// imageCache keeps encoded thumbnails in memory and loads them ahead of time.
// Like the rest of the UI state, it belongs to the UI goroutine.
type imageCache struct {
	load func(ctx context.Context, v video, width, height int) ([]byte, error)
	post func(func()) // runs a function on the UI goroutine

	images  map[imageKey][]byte // nil for those that failed to load
	order   []imageKey          // keys of images, oldest first
	loading map[imageKey]context.CancelFunc
}

func newImageCache(load func(context.Context, video, int, int) ([]byte, error), post func(func())) *imageCache {
	return &imageCache{
		load:    load,
		post:    post,
		images:  make(map[imageKey][]byte),
		loading: make(map[imageKey]context.CancelFunc),
	}
}

// get returns the image for key, or nil if it is not available.
func (c *imageCache) get(key imageKey) []byte { return c.images[key] }

// want loads the images of videos, most important first, and gives up on any
// others. It starts only a few at a time, so it has to be called again when
// one arrives.
func (c *imageCache) want(ctx context.Context, videos []video, height int) {
	keys := make([]imageKey, len(videos))
	for i, v := range videos {
		keys[i] = newImageKey(v, height)
	}
	for key, cancel := range c.loading {
		if !slices.Contains(keys, key) {
			cancel()
			delete(c.loading, key)
		}
	}
	for i, key := range keys {
		if len(c.loading) >= maxLoading {
			return
		}
		_, done := c.images[key]
		_, running := c.loading[key]
		if !done && !running {
			c.start(ctx, key, videos[i])
		}
	}
}

func (c *imageCache) start(ctx context.Context, key imageKey, v video) {
	ctx, cancel := context.WithCancel(ctx)
	c.loading[key] = cancel
	go func() {
		data, err := c.load(ctx, v, key.width, key.height)
		if err != nil {
			data = nil
		}
		c.post(func() {
			if ctx.Err() != nil {
				return // no longer wanted
			}
			cancel()
			delete(c.loading, key)
			c.add(key, data)
		})
	}()
}

func (c *imageCache) add(key imageKey, data []byte) {
	c.images[key] = data
	c.order = append(c.order, key)
	if len(c.order) > maxImages {
		delete(c.images, c.order[0])
		c.order = c.order[1:]
	}
}

// forget drops the images of a video, to load them again.
func (c *imageCache) forget(id string) {
	c.order = slices.DeleteFunc(c.order, func(key imageKey) bool {
		if key.id == id {
			delete(c.images, key)
		}
		return key.id == id
	})
}

// retry forgets that key failed to load, if it did.
func (c *imageCache) retry(key imageKey) {
	if data, ok := c.images[key]; ok && data == nil {
		delete(c.images, key)
		c.order = slices.DeleteFunc(c.order, func(k imageKey) bool { return k == key })
	}
}
