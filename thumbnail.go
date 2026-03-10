package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/mattn/go-sixel"
	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
)

const maxThumbSize = 4 << 20

// thumbnails downloads video thumbnails, keeping them in dir.
type thumbnails struct {
	dir    string
	client *http.Client
}

func newThumbnails(dir string) *thumbnails {
	return &thumbnails{dir: dir, client: &http.Client{Timeout: 10 * time.Second}}
}

// sixel returns the thumbnail of v scaled to fit width by height pixels and
// encoded for the terminal.
func (t *thumbnails) sixel(ctx context.Context, v video, width, height int) ([]byte, error) {
	data, err := t.load(ctx, v)
	if err != nil {
		return nil, err
	}
	src, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("decode thumbnail: %w", err)
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}

	dst := image.NewRGBA(fit(src.Bounds().Size(), width, height))
	draw.CatmullRom.Scale(dst, dst.Bounds(), src, src.Bounds(), draw.Src, nil)

	var buf bytes.Buffer
	enc := sixel.NewEncoder(&buf)
	enc.Dither = true
	if err := enc.Encode(dst); err != nil {
		return nil, fmt.Errorf("encode thumbnail: %w", err)
	}
	return buf.Bytes(), nil
}

// fit returns the largest rectangle with the proportions of size that fits
// into width by height.
func fit(size image.Point, width, height int) image.Rectangle {
	if size.X*height > size.Y*width {
		return image.Rect(0, 0, width, max(1, size.Y*width/size.X))
	}
	return image.Rect(0, 0, max(1, size.X*height/size.Y), height)
}

func (t *thumbnails) load(ctx context.Context, v video) ([]byte, error) {
	path := filepath.Join(t.dir, v.ID)
	if data, err := os.ReadFile(path); err == nil {
		return data, nil
	}

	data, err := t.download(ctx, v.Thumbnail)
	if err != nil {
		// This one exists for every video, unlike the listed sizes.
		data, err = t.download(ctx, "https://i.ytimg.com/vi/"+v.ID+"/mqdefault.jpg")
	}
	if err != nil {
		return nil, err
	}
	// A failed cache write only costs a repeated download.
	_ = writeFile(path, data)
	return data, nil
}

func (t *thumbnails) download(ctx context.Context, url string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := t.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("download thumbnail: %s", resp.Status)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxThumbSize+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxThumbSize {
		return nil, errors.New("download thumbnail: too large")
	}
	return data, nil
}
