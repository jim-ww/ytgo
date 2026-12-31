package main

import (
	"cmp"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/clipperhouse/displaywidth"
	"github.com/gdamore/tcell/v3"
	"github.com/gdamore/tcell/v3/color"
)

// Rows of the screen, from the top. The last three are for the player, the status
// and the key hints.
const (
	tabRow   = 0
	inputRow = 1
	listTop  = 3

	itemHeight = 2
)

// The colors come from the terminal's palette to follow its theme.
var (
	styleText     = tcell.StyleDefault
	styleBold     = styleText.Bold(true)
	styleDim      = styleText.Dim(true)
	styleAccent   = styleText.Foreground(color.XTerm4)
	styleSelected = styleAccent.Bold(true)
	styleSaved    = styleText.Foreground(color.XTerm3)
	styleActive   = styleSelected.Reverse(true)
)

// layout divides the screen between the list and the preview.
type layout struct {
	width, height int
	rows          int // videos that fit into the list
	listWidth     int
	preview       rect // empty if there is no space for it
	stacked       bool // preview is below the list instead of beside it
}

type rect struct{ x, y, width, height int }

func newLayout(width, height int) layout {
	const (
		wide        = 90 // enough for list and preview side by side
		narrow      = 50 // the same, if there is no height for stacking
		stackWidth  = 20
		stackHeight = 9
	)
	space := max(0, height-listTop-3)
	lay := layout{width: width, height: height, listWidth: width, rows: max(1, space/itemHeight)}
	switch {
	case width < wide && width >= stackWidth && space >= stackHeight:
		strip := min(max(4, space*2/5), 16)
		lay.stacked = true
		lay.rows = (space - strip - 1) / itemHeight
		top := lay.rows*itemHeight + 1
		lay.preview = rect{1, listTop + top, width - 2, space - top}
	case width >= narrow:
		w := width * 2 / 5
		lay.preview = rect{width - w - 1, listTop, w, space}
		lay.listWidth = width - w - 3
	}
	return lay
}

func (a *app) layout() layout { return newLayout(a.screen.Size()) }

// draw brings the screen up to date with the state of a.
func (a *app) draw() {
	lay := a.layout()
	a.screen.Clear()
	a.screen.HideCursor()

	a.drawTabs(lay)
	var thumb thumbnail
	if a.picker != nil {
		a.drawPicker(lay)
	} else {
		a.drawInput(lay)
		a.drawList(lay)
		if v, ok := a.tab.current(); ok && lay.preview.height > 0 {
			thumb = a.drawPreview(lay, v)
		}
	}
	a.drawPlayer(lay)
	a.drawStatus(lay)
	a.drawHints(lay)

	a.setThumbnail(thumb)
	a.loadImages(lay.rows)
	a.screen.Show()
	a.drawThumbnail()
}

// redraw repaints the whole terminal on the next draw.
func (a *app) redraw() {
	a.screen.Sync()
	a.preview.drawn = false
}

// print writes s, cut to width cells, and returns the cell after it.
func (a *app) print(x, y, width int, s string, style tcell.Style) int {
	if width <= 0 {
		return x
	}
	s = displaywidth.TruncateString(s, width, "…")
	a.screen.PutStrStyled(x, y, s, style)
	return x + displaywidth.String(s)
}

func (a *app) drawTabs(lay layout) {
	labels := make([]string, len(a.tabs()))
	total := 1
	for i, l := range a.tabs() {
		name := displaywidth.TruncateString(l.name, 30, "…")
		if l == a.playlist {
			name = a.playlists.name + ": " + name
		}
		labels[i] = fmt.Sprintf(" %d %s ", i+1, name)
		total += displaywidth.String(labels[i]) + 1
	}
	a.tabEnds = a.tabEnds[:0]
	x := 1
	for i, l := range a.tabs() {
		style := styleDim
		if l == a.tab {
			style = styleActive
		} else if total > lay.width {
			labels[i] = fmt.Sprintf(" %d ", i+1)
		}
		x = a.print(x, tabRow, lay.width-x, labels[i], style) + 1
		a.tabEnds = append(a.tabEnds, x)
	}
}

func (a *app) drawInput(lay layout) {
	placeholder := "Filter " + a.tab.name
	switch a.tab {
	case a.search:
		placeholder = "Search YouTube, or enter a link or @channel"
		if a.searchKind != kindAny {
			placeholder = "Search YouTube for " + a.searchKind.String()
			if a.searchKind == kindChannel {
				placeholder += ", or enter a @name"
			}
		}
	case a.channel, a.online:
		placeholder = "Filter loaded videos"
	}
	x := a.drawField(lay, &a.tab.input, placeholder, a.typing)
	if _, rest := a.suggestion(); rest != "" {
		a.print(x, inputRow, lay.width-x, rest, styleDim)
	}
}

// drawField draws in at the top of the screen and returns the cell after it.
func (a *app) drawField(lay layout, in *input, placeholder string, active bool) int {
	const left = 3
	style := styleDim
	if active {
		style = styleAccent
	}
	a.screen.PutStrStyled(1, inputRow, "/", style)
	a.screen.PutStrStyled(0, inputRow+1, strings.Repeat("─", lay.width), style)

	if len(in.text) == 0 {
		a.print(left, inputRow, lay.width-left, placeholder, styleDim)
	}

	// Scroll the text to keep the cursor visible.
	width := lay.width - left - 1
	start := 0
	for start < in.cursor && displaywidth.String(string(in.text[start:in.cursor])) > width {
		start++
	}
	end := a.print(left, inputRow, width+1, string(in.text[start:]), styleText)
	if active {
		a.screen.ShowCursor(left+displaywidth.String(string(in.text[start:in.cursor])), inputRow)
	}
	return end
}

func (a *app) drawList(lay layout) {
	l := a.tab
	if len(l.visible) == 0 {
		message := l.empty
		switch {
		case l.loading:
			message = "Loading…" + l.progress
		case len(l.all) > 0:
			message = "Nothing matches the filter"
		}
		a.print(3, listTop+1, lay.width-3, message, styleDim)
		return
	}

	l.scroll(lay.rows)
	end := min(l.offset+lay.rows, len(l.visible))
	played := 0
	if l == a.queue {
		played = a.played()
	}
	for i, v := range l.visible[l.offset:end] {
		y := listTop + i*itemHeight
		title := styleText
		if l == a.queue && indexOf(l.all[:played], v.ID) >= 0 && v.ID != a.queued {
			title = styleDim
		}
		if l.offset+i == l.selected {
			title = styleSelected
			a.screen.PutStrStyled(0, y, "▌", styleAccent)
			a.screen.PutStrStyled(0, y+1, "▌", styleAccent)
		}
		x := 2
		if l.marked[v.ID] {
			x = a.print(x, y, lay.listWidth-x, "● ", styleSaved)
		}
		a.print(x, y, lay.listWidth-x, v.Title, title)
		if l == a.playlists {
			a.print(2, y+1, lay.listWidth-2, v.Duration, styleDim)
			continue
		}
		x = 2
		if l == a.queue && v.ID == a.queued {
			state := "Played last "
			if a.player != nil {
				state = "Now playing "
			}
			x = a.print(x, y+1, lay.listWidth-x, state, styleSelected)
		}
		if label := v.label(); label != "" && l == a.search && a.searchKind == kindAny {
			x = a.print(x, y+1, lay.listWidth-x, label+" ", styleAccent)
		}
		if a.library.isSaved(v.ID) {
			x = a.print(x, y+1, lay.listWidth-x, "★ ", styleSaved)
		}
		if watched := a.library.watched(v.ID); watched != nil {
			switch {
			case watched.Position > 0:
				x = a.print(x, y+1, lay.listWidth-x, "▶ "+formatDuration(int64(watched.Position))+" ", styleAccent)
			case l != a.history:
				x = a.print(x, y+1, lay.listWidth-x, "✓ ", styleAccent)
			}
		}
		if a.videos.find(v.ID, false) != "" {
			x = a.print(x, y+1, lay.listWidth-x, "↓ ", styleAccent)
		}
		a.print(x, y+1, lay.listWidth-x, joinNonEmpty(" · ", v.Channel, v.Duration, v.Views, v.age()), styleDim)
	}
}

// drawPreview shows the details of v next to the space for its thumbnail,
// which it returns.
func (a *app) drawPreview(lay layout, v video) thumbnail {
	const detailsHeight = 7 // to keep free below the image

	area := lay.preview
	var thumb thumbnail
	if a.preview.supported && v.ID != "" {
		cellW, cellH := a.cellSize()
		cols, rows := area.width, max(area.height/2, area.height-detailsHeight)
		if lay.stacked {
			cols, rows = area.width/2, area.height
		}
		// As high as a video of 16:9 can be, in whole sixels, which are 6 pixels high.
		h := min(cols*cellW*9/16, rows*cellH)
		h -= h % 6
		if h > 0 {
			key := newImageKey(v, h)
			w := key.width
			thumb = thumbnail{
				image: key,
				area:  rect{area.x, area.y, (w + cellW - 1) / cellW, (h + cellH - 1) / cellH},
			}
			if lay.stacked {
				area.x += thumb.area.width + 2
				area.width -= thumb.area.width + 2
			} else {
				area.y += thumb.area.height + 1
				area.height -= thumb.area.height + 1
			}
		}
	}

	y, bottom := area.y, area.y+area.height
	for _, line := range wrap(v.Title, area.width) {
		if y >= bottom {
			break
		}
		a.print(area.x, y, area.width, line, styleBold)
		y++
	}
	if area.height > detailsHeight {
		y++
	}
	name := v.Channel
	if sub := a.library.subscription(v.ChannelID); sub != nil {
		name = joinNonEmpty(" ", name, "("+joinNonEmpty(": ", "subscribed", strings.Join(sub.Tags, ", "))+")")
	}
	for _, s := range []string{v.label(), name, v.Duration, v.Views, v.age()} {
		if s != "" && y < bottom {
			a.print(area.x, y, area.width, s, styleText)
			y++
		}
	}
	return thumb
}

func (a *app) drawStatus(lay layout) {
	y := lay.height - 2
	right := lay.width - 1
	if l := a.tab; len(l.visible) > 0 && l != a.playlists && a.picker == nil {
		position := fmt.Sprintf("%d/%d", l.selected+1, len(l.visible))
		if n := len(l.markedVideos()); n > 0 {
			position = fmt.Sprintf("%d marked  ", n) + position
		}
		if l.ytdlp {
			position = "via yt-dlp  " + position
		}
		if l == a.subscriptions {
			position = orderName(a.feedOrder()) + "  " + position
		} else if order := a.currentOrder(); order != nil && *order != "" {
			position = orderName(*order) + "  " + position
		}
		if l.loading {
			position = "Loading…" + l.progress + "  " + position
		}
		right -= displaywidth.String(position)
		a.print(right, y, lay.width-right, position, styleDim)
	}

	if a.leaving {
		a.print(1, y, right-2, "Keep playing in the background?", styleSelected)
		return
	}
	a.print(1, y, right-2, a.status, styleText)
}

// drawPlayer shows what is playing, or how the next video will.
func (a *app) drawPlayer(lay layout) {
	y := lay.height - 3
	if p := a.player; p != nil {
		x := a.print(1, y, lay.width-2, a.describe(p)+": ", styleAccent)
		a.print(x, y, lay.width-1-x, p.video.Title, styleAccent)
		return
	}
	mode := "Mode: video"
	if a.library.AudioOnly {
		mode = "Mode: audio only"
	}
	if n := len(a.queue.all) - a.played(); n > 0 {
		mode += fmt.Sprintf(" · %d in the queue", n)
	}
	if a.endless {
		mode += ", then a mix"
	}
	a.print(1, y, lay.width-2, mode, styleDim)
}

// describe returns what p is doing, like "Playing audio 1:02 / 3:45".
func (a *app) describe(p *playback) string {
	now := p.progress
	s := "Playing"
	switch {
	case p.conn != nil && !now.started:
		s = "Starting"
	case now.paused:
		s = "Paused"
	}
	if p.audioOnly {
		s += " audio"
	}
	if now.started {
		s += " " + cmp.Or(formatDuration(int64(now.position)), "0:00")
	}
	if now.started && now.duration > 0 {
		s += " / " + formatDuration(int64(now.duration))
	}
	if now.volume != 0 {
		s += fmt.Sprintf(" (volume %d%%)", 100+now.volume)
	}
	if n := len(a.queue.all); n > 1 || a.endless {
		s += fmt.Sprintf(" · %d of %d", a.played(), n)
	}
	if a.endless {
		s += ", then a mix"
	}
	return s
}

func (a *app) drawHints(lay layout) {
	var hints [][2]string
	switch {
	case a.leaving:
		hints = [][2]string{{"y", "keep playing"}, {"n", "stop"}, {"esc", "cancel"}}
	case a.picker != nil:
		hints = [][2]string{{"enter", "select"}, {"↑ ↓", "move"}, {"esc", "close"}}
	case a.typing && a.tab == a.search:
		hints = [][2]string{{"enter", "search"}, {"ctrl+t", a.searchKind.next().String()}, {"esc", "back"}, {"ctrl+c", "quit"}}
		if a.cfg.SearchHistory && len(a.library.Searches) > 0 {
			hints = slices.Insert(hints, 1, [2]string{"↑ ↓", "history"})
		}
		if search, _ := a.suggestion(); search != "" {
			hints = slices.Insert(hints, 1, [2]string{"tab", "complete"})
		}
	case a.typing:
		hints = [][2]string{{"enter", "keep"}, {"esc", "clear"}, {"ctrl+c", "quit"}}
	default:
		for _, b := range a.bindings() {
			if !b.off && b.hint != "" {
				hints = append(hints, [2]string{b.name(), b.hint})
			}
		}
	}
	x, y := 1, lay.height-1
	for _, h := range hints {
		key, label := h[0], h[1]
		gap := " "
		if len(key) == 1 && len(label) > 1 && strings.EqualFold(key, label[:1]) {
			gap, label = "", label[1:] // the key is part of the word
		}
		if x+displaywidth.String(key+gap+label) > lay.width {
			break
		}
		x = a.print(x, y, lay.width-x, key, styleAccent) + len(gap)
		x = a.print(x, y, lay.width-x, label, styleDim) + 2
	}
}

// thumbnail is an image and its place on the screen, in cells. The zero value
// stands for none.
type thumbnail struct {
	image imageKey
	area  rect
}

// preview tracks the sixel image on the screen, which tcell knows nothing of.
type preview struct {
	supported bool
	thumbnail thumbnail
	drawn     bool

	// Images are too large for the terminal to keep up with a held key, so
	// they wait while the selection is moving.
	moving bool
	rest   <-chan time.Time // fires when the selection has come to rest, nil after that
}

// restDelay is how long the selection has to stay for it not to be moving. It
// is longer than the time between the repeats of a held key.
const restDelay = 150 * time.Millisecond

// rested shows the image that was held back, if any, on the next draw.
func (p *preview) rested() { p.moving, p.rest = false, nil }

// setThumbnail replaces the current image. The place of t stays empty until
// its image is loaded.
func (a *app) setThumbnail(t thumbnail) {
	p := &a.preview
	if t == p.thumbnail {
		return
	}
	p.moving = p.rest != nil
	old := p.thumbnail
	covered := !p.moving && a.images.get(t.image) != nil && t.area == old.area &&
		t.image.width == old.image.width && t.image.height == old.image.height
	if p.drawn && !covered {
		// Unlocking marks the cells as changed, so tcell paints over the image.
		a.screen.LockRegion(old.area.x, old.area.y, old.area.width, old.area.height, false)
	}
	p.thumbnail, p.drawn = t, false
	a.images.retry(t.image)
	p.rest = time.After(restDelay)
}

// loadImages loads the current image and the ones likely to be next.
func (a *app) loadImages(rows int) {
	size := a.preview.thumbnail.image
	if size.height == 0 || a.preview.moving {
		return
	}
	var videos []video
	add := func(l *list, steps ...int) {
		for _, step := range steps {
			if i := l.selected + step; i >= 0 && i < len(l.visible) && l.visible[i].ID != "" {
				videos = append(videos, l.visible[i])
			}
		}
	}
	add(a.tab, 0, 1, -1)
	for _, l := range a.tabs() {
		if l != a.tab {
			add(l, 0)
		}
	}
	add(a.tab, 2, -2, 3, 4, -3, rows, -rows)
	a.images.want(a.ctx, videos, size.height)
}

// drawThumbnail writes the image straight to the terminal. It has to follow
// screen.Show, which would paint over it.
func (a *app) drawThumbnail() {
	p := &a.preview
	data := a.images.get(p.thumbnail.image)
	if data == nil || p.drawn || p.moving {
		return
	}
	if len(a.screen.EventQ()) > 0 {
		return // the next draw follows at once, and may not need the image
	}
	tty, ok := a.screen.Tty()
	if !ok {
		return
	}
	// Save the cursor, move, draw, restore.
	if _, err := io.WriteString(tty, fmt.Sprintf("\x1b7\x1b[%d;%dH%s\x1b8", p.thumbnail.area.y+1, p.thumbnail.area.x+1, data)); err == nil {
		p.drawn = true
		if p.rest != nil {
			p.rest = time.After(restDelay) // writing may have taken a while
		}
	}
}

// cellSize returns the size of a terminal cell in pixels.
func (a *app) cellSize() (width, height int) {
	if tty, ok := a.screen.Tty(); ok {
		if ws, err := tty.WindowSize(); err == nil && ws.Width > 0 && ws.Height > 0 {
			width, height = ws.CellDimensions()
		}
	}
	if width == 0 || height == 0 {
		return 8, 16
	}
	return width, height
}

// wrap breaks s into lines of at most width cells, where words allow it.
func wrap(s string, width int) []string {
	var lines []string
	line := ""
	for _, word := range strings.Fields(s) {
		if line != "" && displaywidth.String(line+" "+word) > width {
			lines = append(lines, line)
			line = ""
		}
		line = joinNonEmpty(" ", line, word)
	}
	return append(lines, line)
}

func joinNonEmpty(sep string, parts ...string) string {
	return strings.Join(slices.DeleteFunc(parts, func(s string) bool { return s == "" }), sep)
}
