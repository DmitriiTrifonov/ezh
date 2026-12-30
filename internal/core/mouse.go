package core

import (
	"time"
	"unicode/utf8"

	"github.com/DmitriiTrifonov/ezh/internal/edit"
	"github.com/DmitriiTrifonov/ezh/internal/ui"
	"github.com/DmitriiTrifonov/ezh/internal/vim"
)

// MouseAction is what the left button or the wheel did.
type MouseAction uint8

const (
	Press MouseAction = iota
	Drag
	Release
	WheelUp
	WheelDown
	Context
	Middle
)

// Mouse is a mouse event in screen cells.
type Mouse struct {
	X, Y   int
	Action MouseAction
	Ctrl   bool // Ctrl was held during the event
	Shift  bool // Shift was held during the event
}

const (
	multiClick  = 400 * time.Millisecond
	wheelStep   = 3
	maxClickRun = 3 // single, double (word), triple (line)
)

// Mouse handles a mouse event (docs/ARCHITECTURE.md, section 6): a click
// puts the cursor, a double click selects a word, a triple click a line,
// dragging selects (vim enters Visual mode), the wheel scrolls without
// moving the cursor.
func (c *Core) Mouse(m Mouse) {
	if c.pasting {
		return
	}
	if c.question.active {
		c.questionMouse(m)
		return
	}
	if c.wrapPrompt.active {
		c.wrapPromptMouse(m)
		return
	}
	if c.scrollPrompt.active {
		c.scrollPromptMouse(m)
		return
	}
	if c.closePrompt.active {
		c.closePromptMouse(m)
		return
	}
	if m.Action == Press {
		// A click ends a half-typed key prefix (g, Ctrl-w, Space, Ctrl-q).
		c.gPrefix = false
		c.windowPrefix = false
		c.leader = false
		c.tileLeader = false
		c.gitPrefix = false
		c.bracketDir = 0
		c.detachPrefix = false
	}
	if c.lsp.hover.active {
		c.lsp.hover.active = false
		if m.Action == Press {
			return
		}
	}
	if c.lsp.completion.active && c.completionMouse(m) {
		return
	}
	if c.paletteMouse(m) {
		return
	}
	if c.toolStripMouse(m) {
		return
	}
	if c.terminalMouse(m) {
		return
	}
	originX, originY, width, height := c.editorArea()
	if m.X < originX || m.X >= originX+width || m.Y < originY || m.Y >= originY+height {
		return
	}
	local := Mouse{X: m.X - originX, Y: m.Y - originY, Action: m.Action}
	if m.Action == Context && local.Y == height-2 {
		cx := local.X - c.editorX()
		if c.agentsStatusEnd > c.agentsStatusStart && cx >= c.agentsStatusStart && cx < c.agentsStatusEnd {
			c.openAgentMenu(m.X, m.Y, "")
			return
		}
	}
	if m.Action == Press && local.Y == height-2 {
		// The bottom row is the status bar: clicking the project badge toggles
		// the project tile, clicking a collapsed panel reopens it, and clicking
		// the git branch badge opens the git tile.
		cx := local.X - c.editorX()
		if c.projectStatusEnd > c.projectStatusStart && cx >= c.projectStatusStart && cx < c.projectStatusEnd {
			c.toggleProject()
			return
		}
		if c.markdownStatusEnd > c.markdownStatusStart && cx >= c.markdownStatusStart && cx < c.markdownStatusEnd {
			c.toggleMarkdownPreview()
			return
		}
		for _, h := range c.collapsedHits {
			if cx >= h.start && cx < h.end {
				c.reopenCollapsed(h.id)
				return
			}
		}
		if c.gitStatusEnd > c.gitStatusStart && cx >= c.gitStatusStart && cx < c.gitStatusEnd {
			c.openGitBranchesTile()
			return
		}
	}
	if m.Action == Context {
		c.FocusEditor()
		c.focusSplitAt(local.X)
		if c.markdownPreview {
			c.openContext(m.X, m.Y)
			return
		}
		if tc, ok := c.testCaseAt(local.X-c.editorX(), local.Y); ok {
			c.openTestContext(tc, c.doc.Path, m.X, m.Y)
			return
		}
		local.Action = Press
		c.editorMouse(local)
		local.Action = Release
		c.editorMouse(local)
		c.openContext(m.X, m.Y)
		return
	}
	c.editorMouse(local)
}

func (c *Core) editorMouse(m Mouse) {
	if m.Action == Middle {
		if index, ok := c.tabAt(m.X-c.editorX(), m.Y); ok {
			c.closeTabIndex(index, false)
		}
		return
	}
	if m.Action == Press {
		c.FocusEditor()
		c.freeScrollActive = false
	}
	if c.splitMouse(m) {
		return
	}
	switch m.Action {
	case WheelUp, WheelDown:
		n := wheelStep
		if m.Action == WheelUp {
			n = -n
		}
		c.mouseScroll(n)
		return
	case Release:
		c.press.down = false
		return
	}

	if m.Action == Press && c.inCmd {
		c.cancelCmd()
	}
	if m.Action == Press {
		if index, ok := c.tabCloseAt(m.X-c.editorX(), m.Y); ok {
			c.closeTabIndex(index, false)
			return
		}
		if index, ok := c.tabAt(m.X-c.editorX(), m.Y); ok {
			c.switchTab(index)
			return
		}
		if c.breadcrumbRows() > 0 && m.Y == c.tabRows() {
			if sym, ok := c.crumbAt(m.X - c.editorX()); ok {
				if sym >= 0 {
					c.structureJump(sym)
				} else {
					c.documentSymbols()
				}
			}
			return
		}
		if c.markdownPreview {
			c.markdownPreviewClick(m.X-c.editorX(), m.Y)
			return
		}
		if tc, ok := c.testCaseAt(m.X-c.editorX(), m.Y); ok {
			c.runTestCase(tc)
			return
		}
	}
	if c.markdownPreview {
		return
	}
	pos, ok := c.hit(m.X-c.editorX(), m.Y)
	if !ok {
		return
	}
	ed := c.doc.ed
	s := c.text()

	if m.Action == Drag {
		if !c.press.down {
			return
		}
		if c.km.Mode() == vim.Insert {
			c.km.Feed("<Esc>")
			s = c.text()
		}
		if m.Y >= c.textRows()+c.tabRows() { // dragging below the text scrolls
			if tw := c.wrapWidth(s, c.editorWidth()); tw > 0 {
				c.top, c.topWrap = c.stepVisual(s, c.top, c.topWrap, 1, tw)
			} else {
				c.top = min(c.top+1, edit.LastLine(s))
			}
		}
		anchor := edit.ClampNormal(s, c.press.pos)
		ed.SetSels([]edit.Range{{Anchor: anchor, Head: edit.ClampNormal(s, pos), Goal: -1}})
		c.km.EnterSelection()
		c.follow()
		return
	}

	// Press.
	now := c.now()
	if c.press.clicks > 0 && m.X == c.press.x && m.Y == c.press.y && now.Sub(c.press.at) < multiClick {
		c.press.clicks = c.press.clicks%maxClickRun + 1
	} else {
		c.press.clicks = 1
	}
	c.press.down, c.press.pos, c.press.x, c.press.y, c.press.at = true, pos, m.X, m.Y, now

	if c.km.Mode() == vim.Insert && c.press.clicks == 1 {
		ed.SetSels([]edit.Range{edit.Cursor(pos)}) // stay in insert mode, like an IDE
		return
	}
	if c.km.Pending() || c.km.Mode() != vim.Normal {
		c.km.Feed("<Esc>") // leave insert or visual mode, drop a half-typed command
		s = c.text()
	}
	switch c.press.clicks {
	case 1:
		ed.SetSels([]edit.Range{edit.Cursor(edit.ClampNormal(s, pos))})
	case 2:
		start, end, ok := edit.Object(s, pos, 'w', true)
		if !ok || end <= start {
			ed.SetSels([]edit.Range{edit.Cursor(edit.ClampNormal(s, pos))})
			break
		}
		ed.SetSels([]edit.Range{{Anchor: start, Head: edit.Prev(s, end), Goal: -1}})
		c.km.EnterSelection()
	case 3:
		sp := edit.LineSpan(s, pos, pos)
		// The head may sit on the '\n': the whole line with its newline.
		ed.SetSels([]edit.Range{{Anchor: sp.Start, Head: max(edit.Prev(s, sp.End), sp.Start), Goal: -1}})
		c.km.EnterSelection()
	}
	c.follow()
}

// hit maps a screen cell to a text offset: past the end of a line is its
// end, the gutter is the line start, below the text is the last line.
func (c *Core) hit(x, y int) (int, bool) {
	if y < 0 || x < 0 {
		return 0, false
	}
	s := c.text()
	y -= c.tabRows() + c.breadcrumbRows()
	if y < 0 {
		return 0, false
	}
	y = min(y, c.textRows()-1)
	gw := c.gutterWidth(s)
	if tw := c.wrapWidth(s, c.editorWidth()); tw > 0 {
		line, sub, _ := c.visualRowToLine(s, y, c.editorWidth())
		target := max(x-gw, 0)
		return c.offsetAtVisualCol(s, line, sub, target, tw), true
	}
	line := min(c.top+y, edit.LastLine(s))
	start := c.loadLine(s, line)
	if x < gw {
		return start, true
	}
	target := c.left + x - gw
	col := 0
	hints := c.lineHints(start, len(c.line))
	hi := 0
	for i := 0; i < len(c.line); {
		for hi < len(hints) && hints[hi].Offset == start+i {
			w := hintWidth(hints[hi])
			if target < col+w {
				return start + i, true
			}
			col += w
			hi++
		}
		r, n := utf8.DecodeRune(c.line[i:])
		_, w := ui.Glyph(r, col, c.cfg.TabWidth)
		if target < col+w {
			return start + i, true
		}
		col += w
		i += n
	}
	return start + len(c.line), true
}
