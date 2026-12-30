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
	width := max(d, 3) + 1
	if c.gitSigns() {
		width++ // one column for +, ~ and -
	}
	if c.agentSigns() {
		width++ // one column for an agent's +, ~ and -
	}
	if c.testSigns() {
		width++ // one column for the IDEA-style gutter play button
	}
	return width
}

// renderEditor draws the active editor into g. It does not allocate in
// steady state.
func (c *Core) renderEditor(g *ui.Grid) ui.Cursor {
	th := &c.theme
	g.Fill(0, 0, g.W, g.H, ' ', th.Text)
	c.renderTabs(g)
	y0 := c.tabRows()
	if c.breadcrumbRows() > 0 {
		c.renderBreadcrumbs(g)
		y0 += c.breadcrumbRows()
	}
	s := c.text()
	mode := c.km.Mode()
	c.sels = c.doc.ed.AppendSels(c.sels[:0])
	prim := c.sels[len(c.sels)-1]
	cur := ui.Cursor{Shape: ui.CursorHidden}
	if c.markdownPreview {
		c.renderMarkdownPreview(g, y0, c.textRows())
		c.renderStatus(g, s, prim)
		c.renderMessage(g, &cur)
		return cur
	}
	showDiags := len(c.tabs) == 0 || c.doc == c.tabs[c.activeTab].doc
	if showDiags {
		c.ensureDiagnosticSpans()
	}

	rows := c.textRows()
	c.rebuildAgentMarks()
	gw := c.gutterWidth(s)
	gitSigns := c.gitSigns()
	agentSigns := c.agentSigns()
	testSigns := c.testSigns()
	numWidth := gw - 1
	if gitSigns {
		numWidth--
	}
	if agentSigns {
		numWidth--
	}
	if testSigns {
		numWidth--
	}
	gitCol := numWidth
	agentCol := numWidth
	if gitSigns {
		agentCol++
	}
	testCol := agentCol
	if agentSigns {
		testCol++
	}
	tab := c.cfg.TabWidth
	lines := edit.LastLine(s) + 1
	primLine := edit.LineOf(s, prim.Head)
	si, di := 0, 0
	drawGutter := func(line, screenY int) {
		if gw <= 0 {
			return
		}
		st := th.Gutter
		if line == primLine {
			st = th.GutterCur
		}
		c.num = strconv.AppendInt(c.num[:0], int64(line+1), 10)
		x := numWidth - len(c.num)
		for _, b := range c.num {
			g.Set(x, screenY, rune(b), st)
			x++
		}
		if gitSigns {
			if mark, style := c.gitMarkGlyph(line); mark != 0 {
				g.Set(gitCol, screenY, mark, style)
			}
		}
		if agentSigns {
			if mark, style := c.agentMarkGlyph(line); mark != 0 {
				g.Set(agentCol, screenY, mark, style)
			}
		}
		if testSigns {
			if mark, style := c.testMark(line); mark != 0 {
				g.Set(testCol, screenY, mark, style)
			}
		}
		if showDiags && line < len(c.lsp.lineSeverity) {
			if sev := c.lsp.lineSeverity[line]; sev != 0 {
				g.Set(gw-1, screenY, '●', c.diagnosticStyle(int(sev)))
			}
		}
		if mark, style := c.debugMark(line); mark != 0 {
			g.Set(gw-1, screenY, mark, style)
		}
	}
	if tw := g.W - gw; c.cfg.SoftWrap() && tw > 0 {
		y := 0
		line := max(c.top, 0)
		skipSub := max(c.topWrap, 0)
		if line < lines && skipSub > 0 {
			if maxSub := c.lineVisualRowsWithHead(s, line, tw, prim.Head) - 1; skipSub > maxSub {
				skipSub = max(maxSub, 0)
			}
		}
		for y < rows {
			if line >= lines {
				if gw > 0 {
					g.Set(0, y0+y, '~', th.Tilde)
				}
				y++
				line++
				continue
			}
			if skipSub == 0 {
				drawGutter(line, y0+y)
			}
			start := c.loadLine(s, line)
			hints := c.lineHints(start, len(c.line))
			semStart, semEnd, semKind := c.lineSemantic(line, len(c.line))
			sem := 0
			spans := c.doc.lang.Line(line, c.line)
			sp := 0
			ws := c.newEditorWrapState(c.line, start, hints, tw)
			paintWrapped := func(off int, show [2]rune, w int, base ui.Style, drawSub, drawCol int) {
				abs := start + off
				for si < len(c.sels) && c.sels[si].Hi() < abs {
					si++
				}
				st := base
				if showDiags {
					if sev := c.diagnosticSeverityAt(abs, &di); sev != 0 {
						st = c.diagnosticStyle(sev)
					}
				}
				if si < len(c.sels) && c.sels[si].Lo() <= abs {
					r := c.sels[si]
					switch {
					case !r.Collapsed():
						st.Bg = th.Selection.Bg
					case mode != vim.Insert && r != prim:
						st.Attr |= th.Cursor.Attr // a secondary cursor
					}
				}
				sy := y + (drawSub - skipSub)
				if drawSub < skipSub || sy >= rows {
					return
				}
				x := gw + drawCol
				if x >= g.W {
					return
				}
				if x+w > g.W { // wide glyph in a 1-cell text pane
					for k := x; k < g.W; k++ {
						g.Set(k, y0+sy, ' ', st)
					}
					return
				}
				g.Set(x, y0+sy, show[0], st)
				for k := 1; k < w; k++ {
					ch := rune(0)
					if k == 1 && show[1] != 0 {
						ch = show[1]
					} else if show[0] == ' ' {
						ch = ' ' // tab
					}
					g.Set(x+k, y0+sy, ch, st)
				}
			}
			for i := 0; i < len(c.line); {
				ws.wrapBeforeOffset(i)
				// The cursor sits before the hint attached to this offset.
				if start+i == prim.Head {
					cSub, cCol := ws.cursorPosAt(i)
					if sy := y + (cSub - skipSub); cSub >= skipSub && sy < rows {
						cur = c.cursorAtWidth(gw+cCol, y0+sy, gw, g.W, mode)
					}
				}
				for ws.hi < len(ws.hints) && ws.hints[ws.hi].Offset == start+i {
					c.paintInlayHintWrapped(g, ws.hints[ws.hi], gw, y0, y, rows, skipSub, &ws)
					ws.hi++
				}
				for sp < len(spans) && spans[sp].End <= i {
					sp++
				}
				base := th.Text
				if sp < len(spans) && spans[sp].Start <= i {
					base = th.Syntax[spans[sp].Kind]
				}
				for sem < len(semStart) && semEnd[sem] <= i {
					sem++
				}
				if sem < len(semStart) && semStart[sem] <= i {
					base = th.Syntax[semKind[sem]]
				}
				show, w, n, drawSub, drawCol := ws.stepGlyph(i)
				paintWrapped(i, show, w, base, drawSub, drawCol)
				i += n
				if y+(ws.sub-skipSub) >= rows {
					break
				}
			}
			if y+(ws.sub-skipSub) < rows {
				if start+len(c.line) == prim.Head {
					if ws.vcol >= tw {
						ws.newline()
					}
					if sy := y + (ws.sub - skipSub); ws.sub >= skipSub && sy < rows {
						cur = c.cursorAtWidth(gw+ws.vcol, y0+sy, gw, g.W, mode)
					}
				}
				if ws.vcol < tw {
					paintWrapped(len(c.line), [2]rune{' ', 0}, 1, th.Text, ws.sub, ws.vcol)
				}
				for ws.hi < len(ws.hints) && ws.hints[ws.hi].Offset == start+len(c.line) {
					c.paintInlayHintWrapped(g, ws.hints[ws.hi], gw, y0, y, rows, skipSub, &ws)
					ws.hi++
				}
				if blame := c.gitBlameAt(line); blame != "" {
					if sy := y + (ws.sub - skipSub); ws.sub >= skipSub && sy < rows {
						bx := gw + ws.vcol + 2
						if bx > gw && bx < g.W-1 {
							g.Text(bx, y0+sy, g.W-1, blame, th.StatusDim)
						}
					}
				}
			}
			drawn := (ws.sub + 1) - skipSub
			if drawn < 1 {
				drawn = 1
			}
			y += drawn
			line++
			skipSub = 0
		}
		c.renderStatus(g, s, prim)
		c.renderMessage(g, &cur)
		return cur
	}
	for y := 0; y < rows; y++ {
		line := c.top + y
		if line >= lines {
			if gw > 0 {
				g.Set(0, y0+y, '~', th.Tilde)
			}
			continue
		}
		drawGutter(line, y0+y)
		start := c.loadLine(s, line)
		hints := c.lineHints(start, len(c.line))
		hi := 0
		semStart, semEnd, semKind := c.lineSemantic(line, len(c.line))
		sem := 0
		spans := c.doc.lang.Line(line, c.line)
		sp := 0
		col := 0
		paint := func(off int, show [2]rune, w int, base ui.Style) {
			abs := start + off
			for si < len(c.sels) && c.sels[si].Hi() < abs {
				si++
			}
			st := base
			if showDiags {
				if sev := c.diagnosticSeverityAt(abs, &di); sev != 0 {
					st = c.diagnosticStyle(sev)
				}
			}
			if si < len(c.sels) && c.sels[si].Lo() <= abs {
				r := c.sels[si]
				switch {
				case !r.Collapsed():
					st.Bg = th.Selection.Bg
				case mode != vim.Insert && r != prim:
					st.Attr |= th.Cursor.Attr // a secondary cursor
				}
			}
			x := gw + col - c.left
			if col+w <= c.left || x >= g.W {
				return
			}
			if col < c.left || x+w > g.W { // a wide glyph cut by an edge
				for i := max(col, c.left); i < col+w; i++ {
					g.Set(gw+i-c.left, y0+y, ' ', st)
				}
				return
			}
			g.Set(x, y0+y, show[0], st)
			for i := 1; i < w; i++ {
				ch := rune(0)
				if i == 1 && show[1] != 0 {
					ch = show[1]
				} else if show[0] == ' ' {
					ch = ' ' // tab
				}
				g.Set(x+i, y0+y, ch, st)
			}
		}
		for i := 0; i < len(c.line); {
			// The cursor sits before the hint attached to this offset.
			if start+i == prim.Head {
				cur = c.cursorAtWidth(gw+col-c.left, y0+y, gw, g.W, mode)
			}
			for hi < len(hints) && hints[hi].Offset == start+i {
				col = c.paintInlayHint(g, hints[hi], gw, col, y0+y)
				hi++
			}
			r, n := utf8.DecodeRune(c.line[i:])
			for sp < len(spans) && spans[sp].End <= i {
				sp++
			}
			base := th.Text
			if sp < len(spans) && spans[sp].Start <= i {
				base = th.Syntax[spans[sp].Kind]
			}
			for sem < len(semStart) && semEnd[sem] <= i {
				sem++
			}
			if sem < len(semStart) && semStart[sem] <= i {
				base = th.Syntax[semKind[sem]]
			}
			show, w := ui.Glyph(r, col, tab)
			paint(i, show, w, base)
			col += w
			i += n
		}
		// The line end: the '\n' can be selected or carry a cursor.
		if start+len(c.line) == prim.Head {
			cur = c.cursorAtWidth(gw+col-c.left, y0+y, gw, g.W, mode)
		}
		paint(len(c.line), [2]rune{' ', 0}, 1, th.Text)
		for hi < len(hints) && hints[hi].Offset == start+len(c.line) {
			col = c.paintInlayHint(g, hints[hi], gw, col, y0+y)
			hi++
		}
		if blame := c.gitBlameAt(line); blame != "" {
			bx := gw + col - c.left + 2
			if bx > gw && bx < g.W-1 {
				g.Text(bx, y0+y, g.W-1, blame, th.StatusDim)
			}
		}
	}
	c.renderStatus(g, s, prim)
	c.renderMessage(g, &cur)
	return cur
}

func (c *Core) cursorAtWidth(x, y, gw, width int, mode vim.Mode) ui.Cursor {
	if x < gw || x >= width {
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
	y := g.H - 2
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

	// Right side: [diagnostics] [keys] sels line:col.
	c.num = c.num[:0]
	if n := len(c.sels); n > 1 {
		c.num = strconv.AppendInt(c.num, int64(n), 10)
		c.num = append(c.num, " sels  "...)
	}
	if diag := c.lspDiagnosticsText(); diag != "" {
		c.num = append(c.num, diag...)
		c.num = append(c.num, ' ')
	}
	line := edit.LineOf(s, prim.Head)
	c.num = strconv.AppendInt(c.num, int64(line+1), 10)
	c.num = append(c.num, ':')
	c.num = strconv.AppendInt(c.num, int64(c.runeColumn(s, prim.Head)+1), 10)
	c.num = append(c.num, ' ')
	gitText := c.gitStatusText()
	right := len(c.num) + len(c.km.Name()) + 3
	if gitText != "" {
		right += ui.TextWidth(gitText) + 1
	}
	c.gitStatusStart, c.gitStatusEnd = 0, 0
	rx := g.W - right
	if rx > x {
		cx := rx
		if gitText != "" {
			c.gitStatusStart = cx
			cx = g.Text(cx, y, g.W, gitText, th.StatusDim)
			c.gitStatusEnd = cx
			cx++
		}
		g.Text(cx, y, g.W, c.km.Name(), th.StatusDim)
		end := cx + len(c.km.Name()) + 2
		for _, b := range c.num {
			g.Set(end, y, rune(b), th.Status)
			end++
		}
	} else {
		rx = g.W
	}
	c.projectStatusStart, c.projectStatusEnd = 0, 0
	if proj := c.projectName(); proj != "" {
		pw := ui.TextWidth(proj)
		// Keep enough room for the file name on narrow editor panes.
		if rx-1-x >= pw+14 {
			st := th.Status
			st.Attr |= ui.Bold
			c.projectStatusStart = x
			x = g.Text(x, y, rx-1, proj, st)
			c.projectStatusEnd = x
			x = g.Text(x, y, rx-1, "  ", th.Status)
		}
	}
	if c.lsp.text != "" {
		x = g.Text(x, y, rx-1, c.lsp.text, th.StatusDim)
		x = g.Text(x, y, rx-1, "  ", th.Status)
	}
	c.agentsStatusStart, c.agentsStatusEnd = 0, 0
	if c.agentsText != "" {
		c.agentsStatusStart = x
		x = g.Text(x, y, rx-1, c.agentsText, th.StatusDim)
		c.agentsStatusEnd = x
		x = g.Text(x, y, rx-1, "  ", th.Status)
	}
	if len(c.collapsed) > 0 {
		c.collapsedHits = c.collapsedHits[:0]
		x = g.Text(x, y, rx-1, " ▶", th.StatusDim)
		for _, p := range c.collapsed {
			x = g.Text(x, y, rx-1, " ", th.ModeNormal)
			start := x
			x = g.Text(x, y, rx-1, p.title, th.ModeNormal)
			c.collapsedHits = append(c.collapsedHits, collapsedHit{start: start, end: x, id: p.id})
		}
		x = g.Text(x, y, rx-1, "  ", th.Status)
	}
	if debugText := c.debugStatusText(); debugText != "" {
		x = g.Text(x, y, rx-1, debugText, th.StatusDim)
		x = g.Text(x, y, rx-1, "  ", th.Status)
	}

	c.markdownStatusStart, c.markdownStatusEnd = 0, 0
	if c.isMarkdown() {
		label := " Preview "
		if c.markdownPreview {
			label = " Source "
		}
		c.markdownStatusStart = x
		x = g.Text(x, y, rx-1, label, th.ModeNormal)
		c.markdownStatusEnd = x
		x = g.Text(x, y, rx-1, "  ", th.Status)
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
	y := g.H - 1
	if c.inCmd {
		x := g.Text(0, y, g.W, c.cmdPrompt(), c.theme.Text)
		for _, r := range c.cmd {
			x = g.SetRune(x, y, g.W, r, c.theme.Text)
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
