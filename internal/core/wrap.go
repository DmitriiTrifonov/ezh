package core

import (
	"unicode/utf8"

	"github.com/DmitriiTrifonov/ezh/internal/config"
	"github.com/DmitriiTrifonov/ezh/internal/edit"
	"github.com/DmitriiTrifonov/ezh/internal/ui"
	"github.com/DmitriiTrifonov/ezh/internal/vim"
)

type wrapPromptState struct {
	active    bool
	dismissed bool
	selected  int // 0 = enable wrap, 1 = keep horizontal scroll
	x, y      int
	w, h      int
	opt0Y     int
	opt1Y     int
}

const (
	wrapPromptTitle  = " Soft Wrap "
	wrapPromptLine1  = "Line exceeded the editor tile width."
	wrapPromptLine2  = "Wrap long lines visually instead of scrolling?"
	wrapPromptOptOn  = "Enable soft wrap (save wrap = true)"
	wrapPromptOptOff = "Keep horizontal scroll (save wrap = false)"
	wrapPromptHint   = "↑/↓/Tab select · Enter save · Esc later"
)

// WrapPromptActive reports whether the soft-wrap suggestion modal is open.
func (c *Core) WrapPromptActive() bool { return c.wrapPrompt.active }

// TakeWrapSave returns and clears a pending [editor] wrap persistence request.
func (c *Core) TakeWrapSave() (wrap bool, ok bool) {
	if !c.wrapSaveSet {
		return false, false
	}
	wrap = c.wrapSaveVal
	c.wrapSaveSet = false
	return wrap, true
}

func (c *Core) maybePromptWrap(beforeVer uint64) {
	if c.cfg.WrapConfigured() || c.wrapPrompt.dismissed || c.wrapPrompt.active {
		return
	}
	if c.km.Mode() != vim.Insert || c.doc.buf.Version() == beforeVer {
		return
	}
	if c.left <= 0 {
		return
	}
	if c.question.active || c.approval.active || c.merge.active {
		return
	}
	c.wrapPrompt.active = true
	c.wrapPrompt.selected = 0
}

func (c *Core) applyWrapPrompt(enable bool) {
	c.wrapPrompt.active = false
	c.wrapPrompt.dismissed = true
	c.cfg.Wrap = config.BoolPtr(enable)
	c.wrapSaveSet = true
	c.wrapSaveVal = enable
	if enable {
		c.left = 0
		c.topWrap = 0
		c.info("soft wrap enabled (saved to config.toml)")
	} else {
		c.topWrap = 0
		c.info("soft wrap disabled (saved to config.toml)")
	}
	c.follow()
}

func (c *Core) wrapPromptKey(k string) {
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
	case "<Up>", "<Down>", "<Left>", "<Right>", "<Tab>", "<S-Tab>":
		c.wrapPrompt.selected = 1 - c.wrapPrompt.selected
	case "<CR>":
		c.applyWrapPrompt(c.wrapPrompt.selected == 0)
	case "<Esc>", "<C-c>":
		c.wrapPrompt.active = false
		c.wrapPrompt.dismissed = true
		c.info("soft wrap unchanged (:set wrap to enable later)")
	}
}

func (c *Core) wrapPromptMouse(m Mouse) {
	if m.Action != Press {
		return
	}
	p := &c.wrapPrompt
	if m.X < p.x || m.X >= p.x+p.w || m.Y < p.y || m.Y >= p.y+p.h {
		p.active = false
		p.dismissed = true
		c.info("soft wrap unchanged (:set wrap to enable later)")
		return
	}
	if m.Y == p.opt0Y {
		c.applyWrapPrompt(true)
	} else if m.Y == p.opt1Y {
		c.applyWrapPrompt(false)
	}
}

// renderWrapPrompt draws the overflow wrap suggestion modal. It does not allocate.
func (c *Core) renderWrapPrompt(g *ui.Grid, cur ui.Cursor) ui.Cursor {
	if !c.wrapPrompt.active {
		return cur
	}
	width := max(
		ui.TextWidth(wrapPromptLine1),
		ui.TextWidth(wrapPromptLine2),
		ui.TextWidth(wrapPromptOptOn)+4,
		ui.TextWidth(wrapPromptOptOff)+4,
		ui.TextWidth(wrapPromptHint),
	) + 4
	width = min(width, max(g.W-2, 16))
	height := min(8, max(g.H-2, 6))
	x := max((g.W-width)/2, 0)
	y := max((g.H-height)/2, 0)

	c.wrapPrompt.x, c.wrapPrompt.y, c.wrapPrompt.w, c.wrapPrompt.h = x, y, width, height
	c.wrapPrompt.opt0Y, c.wrapPrompt.opt1Y = -1, -1

	th := &c.theme
	g.Fill(x, y, width, height, ' ', th.Status)
	g.Fill(x, y, width, 1, ' ', th.ModeSel)
	g.Text(x+1, y, x+width, wrapPromptTitle, th.ModeSel)

	row := y + 1
	if row < y+height-1 {
		g.Text(x+2, row, x+width-1, wrapPromptLine1, th.Text)
		row++
	}
	if height >= 7 && row < y+height-1 {
		g.Text(x+2, row, x+width-1, wrapPromptLine2, th.Text)
		row++
	}
	if height >= 8 && row < y+height-1 {
		row++ // blank spacer row
	}
	if row < y+height-1 {
		c.wrapPrompt.opt0Y = row
		st := th.Status
		prefix := "  "
		if c.wrapPrompt.selected == 0 {
			st = th.Selection
			st.Attr |= ui.Reverse
			prefix = "▸ "
		}
		g.Fill(x+1, row, max(width-2, 0), 1, ' ', st)
		tx := g.Text(x+2, row, x+width-1, prefix, st)
		g.Text(tx, row, x+width-1, wrapPromptOptOn, st)
		row++
	}
	if row < y+height-1 {
		c.wrapPrompt.opt1Y = row
		st := th.Status
		prefix := "  "
		if c.wrapPrompt.selected == 1 {
			st = th.Selection
			st.Attr |= ui.Reverse
			prefix = "▸ "
		}
		g.Fill(x+1, row, max(width-2, 0), 1, ' ', st)
		tx := g.Text(x+2, row, x+width-1, prefix, st)
		g.Text(tx, row, x+width-1, wrapPromptOptOff, st)
	}
	g.Text(x+2, y+height-1, x+width-1, wrapPromptHint, th.StatusDim)
	return ui.Cursor{Shape: ui.CursorHidden}
}

// wrapWidth returns the soft-wrap text width for an editor pane of width paneW,
// or 0 when soft wrap is disabled or there is no room for text.
func (c *Core) wrapWidth(s edit.Text, paneW int) int {
	if !c.cfg.SoftWrap() {
		return 0
	}
	tw := paneW - c.gutterWidth(s)
	if tw <= 0 {
		return 0
	}
	return tw
}

// glyphWrap returns the rendered glyph, its cell width and whether it wraps
// onto the next visual row of width tw starting from visual column vcol.
func glyphWrap(r rune, vcol, tab, tw int) (show [2]rune, w int, wrapped bool) {
	if vcol >= tw {
		vcol = 0
		wrapped = true
	}
	show, w = ui.Glyph(r, vcol, tab)
	if r == '\t' {
		if vcol+w > tw {
			w = tw - vcol
		}
		return show, w, wrapped
	}
	if vcol > 0 && vcol+w > tw {
		return show, w, true
	}
	return show, w, wrapped
}

// hintRuneWrap reports whether a hint cell of width rw wraps to the next visual row.
func hintRuneWrap(rw, vcol, tw int) bool {
	if rw <= 0 {
		return false
	}
	return vcol >= tw || (vcol > 0 && vcol+rw > tw)
}

func firstHintPieceWidth(h InlayHint) int {
	if h.PaddingLeft {
		return 1
	}
	for _, r := range h.Label {
		if w := ui.RuneWidth(r); w > 0 {
			return w
		}
	}
	if h.PaddingRight {
		return 1
	}
	return 0
}

func advanceHintWrap(h InlayHint, sub, vcol, tw int) (int, int) {
	if h.PaddingLeft {
		if hintRuneWrap(1, vcol, tw) {
			sub++
			vcol = 0
		}
		vcol++
	}
	for _, r := range h.Label {
		rw := ui.RuneWidth(r)
		if hintRuneWrap(rw, vcol, tw) {
			sub++
			vcol = 0
		}
		vcol += rw
	}
	if h.PaddingRight {
		if hintRuneWrap(1, vcol, tw) {
			sub++
			vcol = 0
		}
		vcol++
	}
	return sub, vcol
}

// lineVisualRows reports how many visual rows logical line occupies at wrap
// width tw. When tw <= 0 (wrap off), every logical line occupies 1 row.
func (c *Core) lineVisualRows(s edit.Text, line, tw int) int {
	if tw <= 0 {
		return 1
	}
	return c.lineVisualRowsWithHead(s, line, tw, c.primary().Head)
}

func (c *Core) lineVisualRowsWithHead(s edit.Text, line, tw, primHead int) int {
	if tw <= 0 {
		return 1
	}
	start := c.loadLine(s, line)
	hints := c.lineHints(start, len(c.line))
	hi := 0
	tab := c.cfg.TabWidth
	sub, vcol := 0, 0
	for i := 0; i < len(c.line); {
		for hi < len(hints) && hints[hi].Offset == start+i {
			sub, vcol = advanceHintWrap(hints[hi], sub, vcol, tw)
			hi++
		}
		r, n := utf8.DecodeRune(c.line[i:])
		_, w, wrapped := glyphWrap(r, vcol, tab, tw)
		if wrapped {
			sub++
			vcol = 0
		}
		vcol += w
		i += n
	}
	if start+len(c.line) == primHead && vcol >= tw {
		sub++
		vcol = 0
	}
	for hi < len(hints) && hints[hi].Offset == start+len(c.line) {
		sub, vcol = advanceHintWrap(hints[hi], sub, vcol, tw)
		hi++
	}
	return sub + 1
}

// offsetVisualPos maps buffer offset off to its logical line, 0-based wrapped
// sub-row within that line, and visual column within that sub-row.
func (c *Core) offsetVisualPos(s edit.Text, off, tw int) (line, sub, vcol int) {
	line = edit.LineOf(s, off)
	if tw <= 0 {
		return line, 0, c.displayCol(s, off)
	}
	start := c.loadLine(s, line)
	hints := c.lineHints(start, len(c.line))
	hi := 0
	tab := c.cfg.TabWidth
	for i := 0; i < len(c.line); {
		if start+i >= off {
			nextW := 0
			if hi < len(hints) && hints[hi].Offset == start+i {
				nextW = firstHintPieceWidth(hints[hi])
			} else {
				r, _ := utf8.DecodeRune(c.line[i:])
				if r == '\t' {
					nextW = 1
				} else {
					_, nextW = ui.Glyph(r, vcol, tab)
				}
			}
			if vcol >= tw || (vcol > 0 && vcol+nextW > tw) {
				sub++
				vcol = 0
			}
			return line, sub, vcol
		}
		for hi < len(hints) && hints[hi].Offset == start+i {
			sub, vcol = advanceHintWrap(hints[hi], sub, vcol, tw)
			hi++
		}
		r, n := utf8.DecodeRune(c.line[i:])
		_, w, wrapped := glyphWrap(r, vcol, tab, tw)
		if wrapped {
			sub++
			vcol = 0
		}
		vcol += w
		i += n
	}
	if vcol >= tw {
		sub++
		vcol = 0
	}
	return line, sub, vcol
}

// stepVisual advances (line, sub) by delta visual rows (positive downward,
// negative upward), clamped to the document's visual bounds.
func (c *Core) stepVisual(s edit.Text, line, sub, delta, tw int) (int, int) {
	lastLine := edit.LastLine(s)
	if tw <= 0 {
		return min(max(line+delta, 0), lastLine), 0
	}
	primHead := c.primary().Head
	line = min(max(line, 0), lastLine)
	if n := c.lineVisualRowsWithHead(s, line, tw, primHead); sub >= n {
		sub = max(n-1, 0)
	}
	if sub < 0 {
		sub = 0
	}
	if delta > 0 {
		for delta > 0 {
			n := c.lineVisualRowsWithHead(s, line, tw, primHead)
			if sub+delta < n {
				return line, sub + delta
			}
			if line >= lastLine {
				return lastLine, max(n-1, 0)
			}
			delta -= n - sub
			line++
			sub = 0
		}
		return line, sub
	}
	rem := -delta
	for rem > 0 {
		if sub >= rem {
			return line, sub - rem
		}
		if line <= 0 {
			return 0, 0
		}
		rem -= sub + 1
		line--
		sub = max(c.lineVisualRowsWithHead(s, line, tw, primHead)-1, 0)
	}
	return line, sub
}

func cmpVisualPos(line1, sub1, line2, sub2 int) int {
	if line1 != line2 {
		if line1 < line2 {
			return -1
		}
		return 1
	}
	if sub1 != sub2 {
		if sub1 < sub2 {
			return -1
		}
		return 1
	}
	return 0
}

// visualRowToLine maps a 0-based text-area screen row to (logical line, subRow).
// ok is false when targetRow falls past the last line of the buffer; in that
// case it returns the last visual row of the last line.
func (c *Core) visualRowToLine(s edit.Text, targetRow, paneW int) (line, sub int, ok bool) {
	lastLine := edit.LastLine(s)
	tw := c.wrapWidth(s, paneW)
	if tw <= 0 {
		line = c.top + targetRow
		if line > lastLine {
			return lastLine, 0, false
		}
		return max(line, 0), 0, true
	}
	primHead := c.primary().Head
	line = min(max(c.top, 0), lastLine)
	n := c.lineVisualRowsWithHead(s, line, tw, primHead)
	sub = min(max(c.topWrap, 0), max(n-1, 0))
	row := 0
	for {
		avail := n - sub
		if row+avail > targetRow {
			return line, sub + (targetRow - row), true
		}
		row += avail
		if line >= lastLine {
			return lastLine, max(n-1, 0), false
		}
		line++
		sub = 0
		n = c.lineVisualRowsWithHead(s, line, tw, primHead)
	}
}

// offsetAtVisualCol maps (line, targetSub, targetCol) to a buffer byte offset
// when wrapping at width tw.
func (c *Core) offsetAtVisualCol(s edit.Text, line, targetSub, targetCol, tw int) int {
	start := c.loadLine(s, line)
	hints := c.lineHints(start, len(c.line))
	hi := 0
	tab := c.cfg.TabWidth
	sub, vcol := 0, 0
	lastOnRow := start
	hasOnRow := false
	for i := 0; i < len(c.line); {
		for hi < len(hints) && hints[hi].Offset == start+i {
			h := hints[hi]
			if h.PaddingLeft {
				if hintRuneWrap(1, vcol, tw) {
					sub++
					vcol = 0
				}
				if sub > targetSub {
					if hasOnRow {
						return lastOnRow
					}
					return start + i
				}
				if sub == targetSub {
					if targetCol < vcol+1 {
						return start + i
					}
					lastOnRow, hasOnRow = start+i, true
				}
				vcol++
			}
			for _, hr := range h.Label {
				rw := ui.RuneWidth(hr)
				if hintRuneWrap(rw, vcol, tw) {
					sub++
					vcol = 0
				}
				if sub > targetSub {
					if hasOnRow {
						return lastOnRow
					}
					return start + i
				}
				if sub == targetSub {
					if targetCol < vcol+rw {
						return start + i
					}
					lastOnRow, hasOnRow = start+i, true
				}
				vcol += rw
			}
			if h.PaddingRight {
				if hintRuneWrap(1, vcol, tw) {
					sub++
					vcol = 0
				}
				if sub > targetSub {
					if hasOnRow {
						return lastOnRow
					}
					return start + i
				}
				if sub == targetSub {
					if targetCol < vcol+1 {
						return start + i
					}
					lastOnRow, hasOnRow = start+i, true
				}
				vcol++
			}
			hi++
		}
		r, n := utf8.DecodeRune(c.line[i:])
		_, w, wrapped := glyphWrap(r, vcol, tab, tw)
		if wrapped {
			sub++
			vcol = 0
		}
		if sub > targetSub {
			if hasOnRow {
				return lastOnRow
			}
			return start + i
		}
		if sub == targetSub {
			if targetCol < vcol+w {
				return start + i
			}
			lastOnRow, hasOnRow = start+i, true
		}
		vcol += w
		i += n
	}
	return start + len(c.line)
}

// offsetScreenPos returns the editor-local (x, y) position of buffer offset off
// relative to the active pane's text area origin (0, tabRows).
func (c *Core) offsetScreenPos(s edit.Text, off, paneW int) (x, y int) {
	gw := c.gutterWidth(s)
	tw := c.wrapWidth(s, paneW)
	if tw <= 0 {
		line := edit.LineOf(s, off)
		col := c.displayCol(s, off)
		return gw + col - c.left, line - c.top
	}
	line, sub, vcol := c.offsetVisualPos(s, off, tw)
	x = gw + vcol
	primHead := c.primary().Head
	topLine := min(max(c.top, 0), edit.LastLine(s))
	topN := c.lineVisualRowsWithHead(s, topLine, tw, primHead)
	topSub := min(max(c.topWrap, 0), max(topN-1, 0))
	if line < topLine {
		y = -1
		return x, y
	}
	if line == topLine {
		return x, sub - topSub
	}
	y = topN - topSub
	rows := c.textRows()
	for l := topLine + 1; l < line && y < rows+1; l++ {
		y += c.lineVisualRowsWithHead(s, l, tw, primHead)
	}
	y += sub
	return x, y
}

// moveVisualVertical moves every selection up or down by delta visual rows,
// preserving each selection's visual goal column.
func (c *Core) moveVisualVertical(delta int) {
	s := c.text()
	tw := c.wrapWidth(s, c.editorWidth())
	mode := c.km.Mode()
	if tw <= 0 {
		c.doc.ed.Map(func(s edit.Text, r edit.Range) edit.Range {
			p, goal := edit.Vertical(s, r.Head, delta, r.Goal)
			if mode != vim.Insert {
				p = edit.ClampNormal(s, p)
			}
			nr := edit.Cursor(p)
			nr.Goal = goal
			return nr
		})
		c.follow()
		return
	}
	c.doc.ed.Map(func(s edit.Text, r edit.Range) edit.Range {
		line, sub, vcol := c.offsetVisualPos(s, r.Head, tw)
		goal := r.Goal
		if goal < 0 {
			goal = vcol
		}
		targetLine, targetSub := c.stepVisual(s, line, sub, delta, tw)
		if targetLine == line && targetSub == sub {
			return r
		}
		p := c.offsetAtVisualCol(s, targetLine, targetSub, goal, tw)
		if mode != vim.Insert {
			p = edit.ClampNormal(s, p)
		}
		nr := edit.Cursor(p)
		nr.Goal = goal
		return nr
	})
	c.follow()
}
