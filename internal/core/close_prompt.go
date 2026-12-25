package core

import (
	"fmt"

	"github.com/DmitriiTrifonov/ezh/internal/ui"
)

// Actions of the dirty-tab close prompt.
const (
	closeOptSave = iota
	closeOptDiscard
	closeOptCancel
)

type closePromptState struct {
	active   bool
	index    int // tab to close when the prompt resolves
	canSave  bool
	selected int // position in the visible option list
	line1    string
	line2    string
	x, y     int
	w, h     int
	opt0Y    int
	opt1Y    int
	opt2Y    int
}

const (
	closePromptTitle   = " Unsaved Changes "
	closePromptSave    = "Save and close"
	closePromptDiscard = "Discard and close"
	closePromptCancel  = "Cancel"
	closePromptHint    = "↑/↓/Tab select · Enter confirm · Esc cancel"
)

// ClosePromptActive reports whether the dirty-tab close prompt is open.
func (c *Core) ClosePromptActive() bool { return c.closePrompt.active }

// openClosePrompt asks whether a dirty tab should be saved, discarded or
// kept. It is opened from closeTabIndex instead of refusing outright, so a
// stray × click never loses edits silently either.
func (c *Core) openClosePrompt(index int) {
	if index < 0 || index >= len(c.tabs) || c.closePrompt.active {
		return
	}
	d := c.tabs[index].doc
	c.closePrompt = closePromptState{
		active:   true,
		index:    index,
		canSave:  d.Path != "" && !d.conflict,
		selected: 0,
		line1:    fmt.Sprintf("%q has unsaved changes.", d.short()),
		opt0Y:    -1,
		opt1Y:    -1,
		opt2Y:    -1,
	}
	switch {
	case d.Path == "":
		c.closePrompt.line2 = "Scratch buffers have nowhere to save to."
	case d.gone:
		c.closePrompt.line2 = "The file was deleted on disk; saving recreates it."
	case d.conflict:
		c.closePrompt.line2 = "The file changed on disk; saving is unavailable."
	default:
		c.closePrompt.line2 = "Save before closing, or discard the changes."
	}
}

// optionCount is the number of visible options: Save is offered only when
// the buffer has a file name and no disk conflict.
func (p *closePromptState) optionCount() int {
	if p.canSave {
		return 3
	}
	return 2
}

// optionAction maps a visible position to a closeOpt* action.
func (p *closePromptState) optionAction(pos int) int {
	if p.canSave {
		return pos
	}
	if pos == 0 {
		return closeOptDiscard
	}
	return closeOptCancel
}

// optionLabel returns the label for a visible position.
func (p *closePromptState) optionLabel(pos int) string {
	switch p.optionAction(pos) {
	case closeOptSave:
		return closePromptSave
	case closeOptDiscard:
		return closePromptDiscard
	default:
		return closePromptCancel
	}
}

func (c *Core) closePromptCancel() {
	c.closePrompt.active = false
	c.closePrompt.index = -1
}

func (c *Core) closePromptConfirm(pos int) {
	p := c.closePrompt
	c.closePrompt.active = false
	c.closePrompt.index = -1
	if p.index < 0 || p.index >= len(c.tabs) {
		return
	}
	switch p.optionAction(pos) {
	case closeOptSave:
		c.closePromptSave(p.index)
	case closeOptDiscard:
		c.closeTabIndex(p.index, true)
	}
}

// closePromptSave saves the targeted tab without switching to it, then
// closes it. On failure the tab stays and the dialog closes with an error.
func (c *Core) closePromptSave(index int) {
	d := c.tabs[index].doc
	if d.Path == "" {
		c.fail("no file name: :w <path> saves, :tabclose! discards")
		return
	}
	if d.conflict {
		c.fail(fmt.Sprintf("%q changed on disk since it was loaded: :w! overwrites it, :e! loads it", d.short()))
		return
	}
	n, err := d.save()
	if err != nil {
		c.fail(fmt.Sprintf("write %q: %v", d.short(), err))
		return
	}
	c.savedPaths = append(c.savedPaths, d.Path)
	c.gitDocChanged()
	c.info(fmt.Sprintf("%q %dL, %dB written", d.short(), d.buf.Snapshot().LineCount(), n))
	c.closeTabIndex(index, true)
}

func (c *Core) closePromptKey(k string) {
	if c.detachPrefix {
		c.detachPrefix = false
		if k == "d" || k == "D" || k == "в" || k == "В" {
			c.detach = true
		}
		return
	}
	if k == "<C-q>" {
		c.detachPrefix = true
		return
	}
	switch k {
	case "<Up>", "<Left>", "<S-Tab>":
		c.closePrompt.selected = (c.closePrompt.selected - 1 + c.closePrompt.optionCount()) % c.closePrompt.optionCount()
	case "<Down>", "<Right>", "<Tab>":
		c.closePrompt.selected = (c.closePrompt.selected + 1) % c.closePrompt.optionCount()
	case "<CR>":
		c.closePromptConfirm(c.closePrompt.selected)
	case "<Esc>", "<C-c>":
		c.closePromptCancel()
	}
}

func (c *Core) closePromptMouse(m Mouse) {
	if m.Action != Press {
		return
	}
	p := &c.closePrompt
	if m.X < p.x || m.X >= p.x+p.w || m.Y < p.y || m.Y >= p.y+p.h {
		c.closePromptCancel()
		return
	}
	switch m.Y {
	case p.opt0Y:
		c.closePromptConfirm(0)
	case p.opt1Y:
		c.closePromptConfirm(1)
	case p.opt2Y:
		c.closePromptConfirm(2)
	}
}

// renderClosePrompt draws the dirty-tab close prompt. It does not allocate.
func (c *Core) renderClosePrompt(g *ui.Grid, cur ui.Cursor) ui.Cursor {
	if !c.closePrompt.active {
		return cur
	}
	p := &c.closePrompt
	n := p.optionCount()
	width := max(ui.TextWidth(closePromptTitle), ui.TextWidth(p.line1), ui.TextWidth(p.line2), ui.TextWidth(closePromptHint)) + 4
	for i := 0; i < n; i++ {
		width = max(width, ui.TextWidth(p.optionLabel(i))+4)
	}
	width = min(width, max(g.W-2, 16))
	height := 1 + n + 4 // title, two detail lines, spacer, options, hint
	if height > g.H {
		height = g.H
	}
	x, y := max((g.W-width)/2, 0), max((g.H-height)/2, 0)
	p.x, p.y, p.w, p.h = x, y, width, height
	p.opt0Y, p.opt1Y, p.opt2Y = -1, -1, -1

	th := &c.theme
	g.Fill(x, y, width, height, ' ', th.Status)
	g.Fill(x, y, width, 1, ' ', th.ModeSel)
	g.Text(x+1, y, x+width, closePromptTitle, th.ModeSel)

	row := y + 1
	// Detail lines are dropped first when the screen is too short to fit
	// every option plus the hint.
	if row < y+height-1-n {
		g.Text(x+2, row, x+width-1, p.line1, th.Text)
		row++
	}
	if p.line2 != "" && row < y+height-1-n {
		g.Text(x+2, row, x+width-1, p.line2, th.Text)
		row++
	}
	if row < y+height-1-n {
		row++ // blank spacer row
	}
	for i := 0; i < n && row < y+height-1; i++ {
		switch i {
		case 0:
			p.opt0Y = row
		case 1:
			p.opt1Y = row
		case 2:
			p.opt2Y = row
		}
		st, prefix := th.Status, "  "
		if p.selected == i {
			st = th.Selection
			st.Attr |= ui.Reverse
			prefix = "▸ "
		}
		g.Fill(x+1, row, max(width-2, 0), 1, ' ', st)
		tx := g.Text(x+2, row, x+width-1, prefix, st)
		g.Text(tx, row, x+width-1, p.optionLabel(i), st)
		row++
	}
	g.Text(x+2, y+height-1, x+width-1, closePromptHint, th.StatusDim)
	return ui.Cursor{Shape: ui.CursorHidden}
}
