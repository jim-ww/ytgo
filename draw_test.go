package main

import "testing"

func TestLayoutFits(t *testing.T) {
	for w := 1; w <= 250; w++ {
		for h := 1; h <= 100; h++ {
			lay := newLayout(w, h)
			p := lay.preview
			listBottom := listTop + lay.rows*itemHeight
			if lay.rows < 1 || p.width < 0 || p.height < 0 {
				t.Fatalf("%dx%d: %+v", w, h, lay)
			}
			if p.height == 0 {
				continue
			}
			if p.x+p.width > w || p.y+p.height > h-2 {
				t.Fatalf("%dx%d: preview leaves the screen: %+v", w, h, lay)
			}
			if p.x < lay.listWidth && p.y < listBottom {
				t.Fatalf("%dx%d: preview overlaps the list: %+v", w, h, lay)
			}
		}
	}
}

func TestLayoutShowsPreview(t *testing.T) {
	tests := []struct {
		width, height int
		stacked       bool
	}{
		{200, 50, false},
		{100, 24, false},
		{80, 24, true},
		{40, 15, true},
		{60, 12, false},
	}
	for _, tt := range tests {
		lay := newLayout(tt.width, tt.height)
		if lay.preview.height == 0 || lay.stacked != tt.stacked {
			t.Errorf("%dx%d: %+v, want a preview with stacked = %v", tt.width, tt.height, lay, tt.stacked)
		}
	}
}
