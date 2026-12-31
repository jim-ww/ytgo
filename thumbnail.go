package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	_ "image/jpeg"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/mattn/go-sixel"
	"github.com/soniakeys/quant/median"
	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
)

const maxThumbSize = 4 << 20

// thumbModes are which thumbnails to show: any, only those on the disk, or none.
var thumbModes = []string{"all", "saved", "none"}

var errNotSaved = errors.New("thumbnail is not saved")

// thumbnails downloads video thumbnails, keeping them in dir.
type thumbnails struct {
	dir       string
	savedOnly bool
	client    *http.Client
}

func newThumbnails(cfg config) *thumbnails {
	return &thumbnails{dir: cfg.ThumbDir, savedOnly: cfg.Thumbnails != "all", client: &http.Client{Timeout: 10 * time.Second}}
}

// prune deletes the oldest thumbnails until the rest takes at most limit bytes,
// except for the ones to keep.
func (t *thumbnails) prune(limit int64, keep map[string]bool) error {
	return pruneDir(t.dir, limit, func(info fs.FileInfo) (ours, expired bool) {
		return videoID.MatchString(info.Name()) && !keep[info.Name()], false
	})
}

// sixel returns the thumbnail of v sized width by height pixels and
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

	dst := image.NewRGBA(image.Rect(0, 0, width, height))
	draw.BiLinear.Scale(dst, dst.Bounds(), src, crop(src.Bounds(), width, height), draw.Src, nil)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}

	var buf bytes.Buffer
	enc := sixel.NewEncoder(&buf)
	// Without dithering, which would double what the terminal has to read.
	enc.Palette = palette(dst)
	if err := enc.Encode(dst); err != nil {
		return nil, fmt.Errorf("encode thumbnail: %w", err)
	}
	return buf.Bytes(), nil
}

// palette returns the colors to show img with. It picks them from a small copy,
// as looking at every pixel takes longer than all other steps together.
func palette(img image.Image) color.Palette {
	const (
		width, height = 120, 68
		colors        = 255 // the most the encoder takes
	)
	small := image.NewRGBA(image.Rect(0, 0, width, height))
	draw.NearestNeighbor.Scale(small, small.Bounds(), img, img.Bounds(), draw.Src, nil)
	return median.Quantizer(0).Quantize(make(color.Palette, 0, colors), small)
}

// crop returns the largest centered part of r with the proportions of width by
// height. It cuts the black bars off 4:3 thumbnails.
func crop(r image.Rectangle, width, height int) image.Rectangle {
	w, h := r.Dx(), r.Dy()
	if w*height > h*width {
		w = max(1, h*width/height)
	} else {
		h = max(1, w*height/width)
	}
	corner := r.Min.Add(image.Pt((r.Dx()-w)/2, (r.Dy()-h)/2))
	return image.Rectangle{Min: corner, Max: corner.Add(image.Pt(w, h))}
}

func (t *thumbnails) load(ctx context.Context, v video) ([]byte, error) {
	if v.kind == kindVideo {
		if data, err := os.ReadFile(filepath.Join(t.dir, v.ID)); err == nil {
			return data, nil
		}
	}
	if t.savedOnly {
		return nil, errNotSaved
	}
	return t.fetch(ctx, v)
}

// fetch downloads the thumbnail of v, replacing the one on the disk. Those of
// playlists and channels are not saved, as they change.
func (t *thumbnails) fetch(ctx context.Context, v video) ([]byte, error) {
	if v.kind != kindVideo {
		url := v.Thumbnail
		if strings.HasPrefix(url, "//") {
			url = "https:" + url
		}
		return t.download(ctx, url)
	}
	// Not every video comes with a URL. Of the well-known ones, the large size
	// may be missing, but the small one always exists.
	base := "https://i.ytimg.com/vi/" + v.ID
	var data []byte
	var err error
	for _, url := range []string{v.Thumbnail, base + "/hq720.jpg", base + "/mqdefault.jpg"} {
		if url == "" {
			continue
		}
		if data, err = t.download(ctx, url); err == nil {
			break
		}
	}
	if err != nil {
		return nil, err
	}
	// A failed cache write only costs a repeated download.
	_ = writeFile(filepath.Join(t.dir, v.ID), data)
	return data, nil
}

func (t *thumbnails) download(ctx context.Context, url string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	setBrowserHeaders(req)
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
