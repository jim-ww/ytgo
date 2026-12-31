package main

import (
	"strings"

	"github.com/gdamore/tcell/v3"
)

// picker lets the user choose from a list of names, narrowed down by typing.
// With create set, it also offers to use the typed text as a new name.
type picker struct {
	title    string
	all      []choice
	visible  []choice
	input    input
	selected int
	offset   int

	create      func(name string)
	createLabel string
}

type choice struct {
	name   string
	detail string
	pick   func()
}

func newPicker(title string, choices []choice) *picker {
	return &picker{title: title, all: choices, visible: choices}
}

func (p *picker) filter() {
	name := strings.TrimSpace(p.input.String())
	text := strings.ToLower(name)
	exists := false
	p.visible = nil
	for _, c := range p.all {
		if strings.Contains(strings.ToLower(c.name+" "+c.detail), text) {
			p.visible = append(p.visible, c)
		}
		exists = exists || strings.EqualFold(c.name, name)
	}
	if p.create != nil && name != "" && !exists {
		p.visible = append(p.visible, choice{p.createLabel + name, "", func() { p.create(name) }})
	}
	p.selected = 0
}

func (p *picker) paste(ev *tcell.EventKey) {
	if ev.Key() == tcell.KeyRune {
		p.input.insert(ev.Str())
		p.filter()
	}
}

func (p *picker) move(step int) {
	p.selected = max(0, min(p.selected+step, len(p.visible)-1))
}

func (a *app) handlePickerKey(key string, ev *tcell.EventKey) {
	p := a.picker
	switch key {
	case "esc":
		a.picker = nil
	case "enter":
		a.pick()
	case "down", "ctrl+n", "tab":
		p.move(1)
	case "up", "ctrl+p", "shift+tab":
		p.move(-1)
	case "pgdn":
		p.move(10)
	case "pgup":
		p.move(-10)
	default:
		if p.input.edit(key, ev) {
			p.filter()
		}
	}
}

// pick closes the picker with the selected choice.
func (a *app) pick() {
	p := a.picker
	a.picker = nil
	if len(p.visible) > 0 {
		p.visible[p.selected].pick()
	}
}

func (a *app) clickPicker(y int) {
	p := a.picker
	if i := p.offset + y - listTop; y >= listTop && y < listTop+pickerRows(a.layout()) && i < len(p.visible) {
		p.selected = i
		a.pick()
	}
}

func pickerRows(lay layout) int { return max(1, lay.height-listTop-3) }

func (a *app) drawPicker(lay layout) {
	p := a.picker
	a.drawField(lay, &p.input, p.title, true)

	rows := pickerRows(lay)
	p.offset = max(min(p.offset, p.selected), p.selected-rows+1)
	for i, c := range p.visible[p.offset:min(p.offset+rows, len(p.visible))] {
		style := styleText
		if p.offset+i == p.selected {
			style = styleSelected
			a.screen.PutStrStyled(0, listTop+i, "▌", styleAccent)
		}
		x := a.print(2, listTop+i, lay.width-2, c.name, style)
		a.print(x+1, listTop+i, lay.width-x-1, c.detail, styleDim)
	}
}
