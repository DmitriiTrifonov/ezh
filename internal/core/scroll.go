package core

import (
	"github.com/DmitriiTrifonov/ezh/internal/edit"
	"github.com/DmitriiTrifonov/ezh/internal/ui"
)

type scrollPromptState struct {
	active    bool
	dismissed bool
	selected  int
	delta     int
	x, y      int
	w, h      int
	opt0Y     int
	opt1Y     int
}

const (
	scrollPromptTitle  = " Mouse Scrolling "
	scrollPromptLine   = "How should the mouse wheel scroll the editor?"
	scrollPromptFree   = "Free: scroll the whole file without returning to the cursor"
	scrollPromptCursor = "Cursor: return to the cursor on the next key press"
	scrollPromptHint   = "↑/↓/Tab select · Enter save · Esc later"
)

func (c *Core) ScrollPromptActive() bool { return c.scrollPrompt.active }

func (c *Core) TakeScrollSave() (mode string, ok bool) {
	if !c.scrollSaveSet {
		return "", false
	}
	mode = c.scrollSaveVal
	c.scrollSaveSet = false
	return mode, true
}

func (c *Core) mouseScroll(delta int) {
	if c.cfg.MouseScroll == "" && !c.scrollPrompt.dismissed {
		c.scrollPrompt.active = true
		c.scrollPrompt.selected = 0
		c.scrollPrompt.delta = delta
		return
	}
	c.scrollEditor(delta)
}

func (c *Core) scrollEditor(delta int) {
	if c.markdownPreview {
		c.markdownTop = max(c.markdownTop+delta, 0)
		return
	}
	s := c.text()
	if tw := c.wrapWidth(s, c.editorWidth()); tw > 0 {
		c.top, c.topWrap = c.stepVisual(s, c.top, c.topWrap, delta, tw)
	} else {
		c.top = min(max(c.top+delta, 0), edit.LastLine(s))
		c.topWrap = 0
	}
	c.freeScrollActive = c.cfg.MouseScroll == "free"
}

func (c *Core) setMouseScroll(mode string) {
	c.cfg.MouseScroll = mode
	c.freeScrollActive = false
	c.scrollSaveSet = true
	c.scrollSaveVal = mode
	c.info("mouse scrolling: " + mode + " (saved to config.toml)")
}

func (c *Core) applyScrollPrompt(mode string) {
	c.scrollPrompt.active = false
	c.scrollPrompt.dismissed = true
	c.cfg.MouseScroll = mode
	c.scrollSaveSet = true
	c.scrollSaveVal = mode
	c.scrollEditor(c.scrollPrompt.delta)
	c.info("mouse scrolling: " + mode + " (saved to config.toml)")
}

func (c *Core) scrollPromptKey(k string) {
	if k == "<C-q>" {
		c.detachPrefix = true
		return
	}
	if c.detachPrefix {
		c.detachPrefix = false
		if k == "d" || k == "D" || k == "в" || k == "В" {
			c.detach = true
		}
		return
	}
	switch k {
	case "<Up>", "<Down>", "<Left>", "<Right>", "<Tab>", "<S-Tab>":
		c.scrollPrompt.selected = 1 - c.scrollPrompt.selected
	case "<CR>":
		if c.scrollPrompt.selected == 0 {
			c.applyScrollPrompt("free")
		} else {
			c.applyScrollPrompt("cursor")
		}
	case "<Esc>", "<C-c>":
		c.scrollPrompt.active = false
		c.scrollPrompt.dismissed = true
		c.info("mouse scrolling unchanged (:set scroll=free or :set scroll=cursor)")
	}
}

func (c *Core) scrollPromptMouse(m Mouse) {
	if m.Action != Press {
		return
	}
	p := &c.scrollPrompt
	if m.X < p.x || m.X >= p.x+p.w || m.Y < p.y || m.Y >= p.y+p.h {
		p.active = false
		p.dismissed = true
		return
	}
	if m.Y == p.opt0Y {
		c.applyScrollPrompt("free")
	} else if m.Y == p.opt1Y {
		c.applyScrollPrompt("cursor")
	}
}

func (c *Core) renderScrollPrompt(g *ui.Grid, cur ui.Cursor) ui.Cursor {
	if !c.scrollPrompt.active {
		return cur
	}
	width := max(ui.TextWidth(scrollPromptLine), ui.TextWidth(scrollPromptFree)+4, ui.TextWidth(scrollPromptCursor)+4, ui.TextWidth(scrollPromptHint)) + 4
	width = min(width, max(g.W-2, 16))
	height := min(7, max(g.H-2, 6))
	x, y := max((g.W-width)/2, 0), max((g.H-height)/2, 0)
	c.scrollPrompt.x, c.scrollPrompt.y, c.scrollPrompt.w, c.scrollPrompt.h = x, y, width, height
	c.scrollPrompt.opt0Y, c.scrollPrompt.opt1Y = y+3, y+4
	th := &c.theme
	g.Fill(x, y, width, height, ' ', th.Status)
	g.Fill(x, y, width, 1, ' ', th.ModeSel)
	g.Text(x+1, y, x+width, scrollPromptTitle, th.ModeSel)
	g.Text(x+2, y+1, x+width-1, scrollPromptLine, th.Text)
	for i, label := range []string{scrollPromptFree, scrollPromptCursor} {
		row := y + 3 + i
		st, prefix := th.Status, "  "
		if c.scrollPrompt.selected == i {
			st = th.Selection
			st.Attr |= ui.Reverse
			prefix = "▸ "
		}
		g.Fill(x+1, row, max(width-2, 0), 1, ' ', st)
		tx := g.Text(x+2, row, x+width-1, prefix, st)
		g.Text(tx, row, x+width-1, label, st)
	}
	g.Text(x+2, y+height-1, x+width-1, scrollPromptHint, th.StatusDim)
	return ui.Cursor{Shape: ui.CursorHidden}
}
