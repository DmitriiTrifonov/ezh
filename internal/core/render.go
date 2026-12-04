package core

import (
	"strconv"
	"unicode/utf8"

	"github.com/DmitriiTrifonov/ezh/internal/edit"
	"github.com/DmitriiTrifonov/ezh/internal/ui"
	"github.com/DmitriiTrifonov/ezh/internal/vim"
)

// gutterWidth is the width of the line-number column including the space
// after it, or 0 when line numbers are off.
func (c *Core) gutterWidth(s edit.Text) int {
	if !c.cfg.LineNumbers {
		return 0
	}
	n, d := edit.LastLine(s)+1, 1
	for ; n >= 10; n /= 10 {
		d++
	}
	return max(d, 3) + 1
}

// Render draws a frame into g (resized to the screen) and returns where the
// terminal cursor goes. It does not allocate in steady state.
func (c *Core) Render(g *ui.Grid) ui.Cursor {
	g.Resize(c.w, c.h)
	th := &c.theme
	g.Fill(0, 0, g.W, g.H, ' ', th.Text)
	if c.review.id != "" {
		return c.renderReview(g)
	}
	if c.terminal.id != "" {
		return c.renderTerminal(g)
	}
	s := c.text()
	mode := c.km.Mode()
	c.sels = c.doc.ed.AppendSels(c.sels[:0])
	prim := c.sels[len(c.sels)-1]
	cur := ui.Cursor{Shape: ui.CursorHidden}

	rows := c.textRows()
	gw := c.gutterWidth(s)
	tab := c.cfg.TabWidth
	lines := edit.LastLine(s) + 1
	primLine := edit.LineOf(s, prim.Head)
	si := 0
	for y := 0; y < rows; y++ {
		line := c.top + y
		if line >= lines {
			if gw > 0 {
				g.Set(0, y, '~', th.Tilde)
			}
			continue
		}
		if gw > 0 {
			st := th.Gutter
			if line == primLine {
				st = th.GutterCur
			}
			c.num = strconv.AppendInt(c.num[:0], int64(line+1), 10)
			x := gw - 1 - len(c.num)
			for _, b := range c.num {
				g.Set(x, y, rune(b), st)
				x++
			}
		}
		start := c.loadLine(s, line)
		spans := c.doc.lang.Line(c.line)
		sp := 0
		col := 0
		paint := func(off int, show [2]rune, w int, base ui.Style) {
			abs := start + off
			for si < len(c.sels) && c.sels[si].Hi() < abs {
				si++
			}
			st := base
			if si < len(c.sels) && c.sels[si].Lo() <= abs {
				r := c.sels[si]
				switch {
				case !r.Collapsed():
					st.Bg = th.Selection.Bg
				case mode != vim.Insert && r != prim:
					st.Attr |= th.Cursor.Attr // a secondary cursor
				}
			}
			if abs == prim.Head {
				cur = c.cursorAt(gw+col-c.left, y, gw, mode)
			}
			x := gw + col - c.left
			if col+w <= c.left || x >= g.W {
				return
			}
			if col < c.left || x+w > g.W { // a wide glyph cut by an edge
				for i := max(col, c.left); i < col+w; i++ {
					g.Set(gw+i-c.left, y, ' ', st)
				}
				return
			}
			g.Set(x, y, show[0], st)
			for i := 1; i < w; i++ {
				ch := rune(0)
				if i == 1 && show[1] != 0 {
					ch = show[1]
				} else if show[0] == ' ' {
					ch = ' ' // tab
				}
				g.Set(x+i, y, ch, st)
			}
		}
		for i := 0; i < len(c.line); {
			r, n := utf8.DecodeRune(c.line[i:])
			for sp < len(spans) && spans[sp].End <= i {
				sp++
			}
			base := th.Text
			if sp < len(spans) && spans[sp].Start <= i {
				base = th.Syntax[spans[sp].Kind]
			}
			show, w := ui.Glyph(r, col, tab)
			paint(i, show, w, base)
			col += w
			i += n
		}
		// The line end: the '\n' can be selected or carry a cursor.
		paint(len(c.line), [2]rune{' ', 0}, 1, th.Text)
	}
	c.renderStatus(g, s, prim)
	c.renderMessage(g, &cur)
	return cur
}

func (c *Core) cursorAt(x, y, gw int, mode vim.Mode) ui.Cursor {
	if x < gw || x >= c.w {
		return ui.Cursor{Shape: ui.CursorHidden}
	}
	shape := ui.CursorBlock
	if mode == vim.Insert {
		shape = ui.CursorBar
	}
	return ui.Cursor{X: x, Y: y, Shape: shape}
}

func (c *Core) renderStatus(g *ui.Grid, s edit.Text, prim edit.Range) {
	th := &c.theme
	y := c.h - 2
	if y < 1 {
		return
	}
	g.Fill(0, y, g.W, 1, ' ', th.Status)
	mode := c.km.Mode()
	mst := th.ModeNormal
	switch mode {
	case vim.Insert:
		mst = th.ModeInsert
	case vim.Visual, vim.VisualLine:
		mst = th.ModeSel
	}
	x := g.Text(0, y, g.W, " ", mst)
	x = g.Text(x, y, g.W, mode.String(), mst)
	x = g.Text(x, y, g.W, " ", mst)
	x++

	// Right side: [keys] sels line:col.
	c.num = c.num[:0]
	if n := len(c.sels); n > 1 {
		c.num = strconv.AppendInt(c.num, int64(n), 10)
		c.num = append(c.num, " sels  "...)
	}
	line := edit.LineOf(s, prim.Head)
	c.num = strconv.AppendInt(c.num, int64(line+1), 10)
	c.num = append(c.num, ':')
	c.num = strconv.AppendInt(c.num, int64(edit.Column(s, prim.Head)+1), 10)
	c.num = append(c.num, ' ')
	right := len(c.num) + len(c.km.Name()) + 3
	rx := g.W - right
	if rx > x {
		g.Text(rx, y, g.W, c.km.Name(), th.StatusDim)
		end := rx + len(c.km.Name()) + 2
		for _, b := range c.num {
			g.Set(end, y, rune(b), th.Status)
			end++
		}
	} else {
		rx = g.W
	}

	d := c.doc
	name := d.Name
	if name == "" {
		name = "[scratch]"
	}
	const dirtyFlag, conflictFlag = " [+]", " [changed on disk]"
	flags := 0
	if d.Dirty() {
		flags += len(dirtyFlag)
	}
	if d.conflict {
		flags += len(conflictFlag)
	}
	// A long name loses its beginning: the file name matters most.
	if room := rx - 1 - x - flags; ui.TextWidth(name) > room {
		if room < 8 {
			name = "" // the flags matter more than a few letters of the name
		} else {
			for ui.TextWidth(name) > room-1 {
				_, n := utf8.DecodeRuneInString(name)
				name = name[n:]
			}
			x = g.Text(x, y, rx-1, "…", th.StatusDim)
		}
	}
	x = g.Text(x, y, rx-1, name, th.Status)
	if d.Dirty() {
		x = g.Text(x, y, rx-1, dirtyFlag, th.Status)
	}
	if d.conflict {
		g.Text(x, y, rx-1, conflictFlag, th.Error)
	}
}

func (c *Core) renderMessage(g *ui.Grid, cur *ui.Cursor) {
	y := c.h - 1
	if c.inCmd {
		x := g.Text(0, y, g.W, ":", c.theme.Text)
		for _, r := range c.cmd {
			x = g.Text(x, y, g.W, string(r), c.theme.Text)
		}
		*cur = ui.Cursor{X: min(x, g.W-1), Y: y, Shape: ui.CursorBar}
		return
	}
	st := c.theme.Message
	if c.msgErr {
		st = c.theme.Error
	}
	g.Text(0, y, g.W, c.msg, st)
}
