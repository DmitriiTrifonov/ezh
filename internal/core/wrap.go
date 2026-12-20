package core

import (
	"unicode"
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
	return glyphWrapAt(r, vcol, 0, 0, tab, tw)
}

// glyphWrapAt returns the rendered glyph, its cell width and whether it wraps
// onto the next visual row of width tw, given the current row's starting
// column rowStart and the continuation row's starting column nextStart.
func glyphWrapAt(r rune, vcol, rowStart, nextStart, tab, tw int) (show [2]rune, w int, wrapped bool) {
	if vcol >= tw {
		vcol = nextStart
		wrapped = true
	}
	show, w = ui.Glyph(r, vcol, tab)
	if r == '\t' {
		if vcol+w > tw {
			w = tw - vcol
		}
		return show, w, wrapped
	}
	if vcol > rowStart && vcol+w > tw {
		return show, w, true
	}
	return show, w, wrapped
}

func isWrapSpace(r rune) bool { return r == ' ' || r == '\t' }

func isIdentRune(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }

func isWordBreakLeft(r rune) bool {
	return isIdentRune(r) || r == ')' || r == ']' || r == '}'
}

func isCJKBreakRune(r rune) bool {
	return (r >= 0x2E80 && r <= 0x2FFF) ||
		(r >= 0x3040 && r <= 0x30FF) ||
		(r >= 0x3400 && r <= 0x4DBF) ||
		(r >= 0x4E00 && r <= 0x9FFF) ||
		(r >= 0xAC00 && r <= 0xD7AF) ||
		(r >= 0xF900 && r <= 0xFAFF) ||
		(r >= 0x20000 && r <= 0x2FA1F)
}

func isNoLineStartRune(r rune) bool {
	switch r {
	case '。', '、', '，', '．', '！', '？', '；', '：',
		'）', '」', '』', '】', '》', '〉',
		'.', ',', '!', '?', ';', ':', ')', ']', '}':
		return true
	}
	return false
}

// isWrapAfter reports whether word wrapping may break immediately after rune r
// inside a non-whitespace run, keeping r on the current row.
func isWrapAfter(prev, r, next rune, hasPrev, hasNext bool) bool {
	if !hasNext {
		return false
	}
	switch r {
	case '-', '–', '—', '‐':
		return hasPrev && !isWrapSpace(next) && next != r && isWordBreakLeft(prev)
	case '/', '\\':
		return hasPrev && !isWrapSpace(prev) && !isWrapSpace(next) && next != r
	case '_':
		return hasPrev && isIdentRune(prev) && isIdentRune(next)
	case '=', '&', '?', ',', ';':
		return hasPrev && !isWrapSpace(prev) && !isWrapSpace(next) && next != r
	case ':':
		return hasPrev && !isWrapSpace(prev) && !isWrapSpace(next) && next != ':' && next != '/' && next != '='
	case '\u200B', '\u00AD':
		return true
	}
	return false
}

// shouldStartNewTokenAfter reports whether the rune following r starts a new
// word-wrap token.
func shouldStartNewTokenAfter(prev, r, next rune, hasPrev, hasNext bool) bool {
	if !hasNext {
		return false
	}
	if isWrapSpace(r) || isWrapSpace(next) {
		return true
	}
	if isWrapAfter(prev, r, next, hasPrev, true) {
		return true
	}
	if isCJKBreakRune(r) && !isNoLineStartRune(next) {
		return true
	}
	if isCJKBreakRune(next) && !isNoLineStartRune(next) {
		return true
	}
	return false
}

// lineBreakIndent returns the visual column where wrapped continuation rows
// begin for line. Whitespace-only lines and very narrow panes (tw < 4) return
// 0; otherwise the leading whitespace width is capped at tw/2.
func lineBreakIndent(line []byte, tab, tw int) int {
	if tw < 4 {
		return 0
	}
	tab = max(tab, 1)
	col, i := 0, 0
	for i < len(line) {
		r, n := utf8.DecodeRune(line[i:])
		if !isWrapSpace(r) {
			break
		}
		_, w := ui.Glyph(r, col, tab)
		col += w
		i += n
	}
	if i >= len(line) {
		return 0
	}
	return min(col, tw/2)
}

func lineBreakIndentString(line string, tab, tw int) int {
	if tw < 4 {
		return 0
	}
	tab = max(tab, 1)
	col, i := 0, 0
	for i < len(line) {
		r, n := utf8.DecodeRuneInString(line[i:])
		if !isWrapSpace(r) {
			break
		}
		_, w := ui.Glyph(r, col, tab)
		col += w
		i += n
	}
	if i >= len(line) {
		return 0
	}
	return min(col, tw/2)
}

// plainTokenExceeds reports whether the unbreakable token starting at byte
// offset i in s (stopping at newline or any break point) is wider than rem
// cells. It scans at most rem cells and never allocates.
func plainTokenExceeds(s string, i, rem int, prev rune, hasPrev bool) bool {
	width := 0
	for j := i; j < len(s); {
		r, n := utf8.DecodeRuneInString(s[j:])
		if r == '\n' || isWrapSpace(r) {
			return false
		}
		width += ui.RuneWidth(r)
		if width > rem {
			return true
		}
		nextPos := j + n
		if nextPos >= len(s) {
			return false
		}
		next, _ := utf8.DecodeRuneInString(s[nextPos:])
		if next == '\n' || shouldStartNewTokenAfter(prev, r, next, hasPrev, true) {
			return false
		}
		prev = r
		hasPrev = true
		j = nextPos
	}
	return false
}

// nextTextWrapRow returns the byte range [start:end] for one wrapped visual
// row of width tw starting at byte offset start in s, the byte offset next at
// which the following visual row resumes, and whether another visual row
// follows. It never allocates.
func nextTextWrapRow(s string, start, tw int, wordWrap, trimAfterWrap bool) (end, next int, more bool) {
	if tw <= 0 {
		tw = 1
	}
	col := 0
	rowHasContent := false
	atTokenStart := true
	var prev rune
	hasPrev := false
	for i := start; i < len(s); {
		r, n := utf8.DecodeRuneInString(s[i:])
		if r == '\n' {
			return i, i + 1, true
		}
		if wordWrap && atTokenStart && rowHasContent && col > 0 && !isWrapSpace(r) {
			if plainTokenExceeds(s, i, tw-col, prev, hasPrev) {
				return i, i, true
			}
		}
		rw := ui.RuneWidth(r)
		if col > 0 && col+rw > tw {
			if trimAfterWrap && r == ' ' {
				next := i + n
				for next < len(s) && s[next] == ' ' {
					next++
				}
				if next < len(s) && s[next] == '\n' {
					return i, next + 1, true
				}
				return i, next, next < len(s)
			}
			return i, i, true
		}
		col += rw
		if !isWrapSpace(r) {
			rowHasContent = true
		}
		nextPos := i + n
		var nextRune rune
		hasNext := false
		if nextPos < len(s) {
			nr, _ := utf8.DecodeRuneInString(s[nextPos:])
			if nr != '\n' {
				nextRune = nr
				hasNext = true
			}
		}
		atTokenStart = shouldStartNewTokenAfter(prev, r, nextRune, hasPrev, hasNext)
		prev = r
		hasPrev = true
		i = nextPos
	}
	return len(s), len(s), false
}

// hintRuneWrapAt reports whether a hint cell of width rw wraps to the next
// visual row starting from vcol on a row whose first cell is rowStart.
func hintRuneWrapAt(rw, vcol, rowStart, tw int) bool {
	if rw <= 0 {
		return false
	}
	return vcol >= tw || (vcol > rowStart && vcol+rw > tw)
}

func inlayHintWidth(h InlayHint) int {
	w := 0
	if h.PaddingLeft {
		w++
	}
	for _, r := range h.Label {
		w += ui.RuneWidth(r)
	}
	if h.PaddingRight {
		w++
	}
	return w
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

// editorWrapState tracks visual row/column placement across a single logical
// editor line so layout, cursor positioning, hit testing and rendering always
// make identical wrap and break-indent decisions without allocating.
type editorWrapState struct {
	line          []byte
	start         int
	hints         []InlayHint
	hi            int
	tab           int
	tw            int
	contIndent    int
	wordWrap      bool
	sub           int
	vcol          int
	rowStart      int
	rowHasContent bool
	atTokenStart  bool
	prevRune      rune
	hasPrev       bool
}

func (c *Core) newEditorWrapState(line []byte, start int, hints []InlayHint, tw int) editorWrapState {
	tab := max(c.cfg.TabWidth, 1)
	contIndent := 0
	if c.cfg.SoftBreakIndent() {
		contIndent = lineBreakIndent(line, tab, tw)
	}
	return editorWrapState{
		line:         line,
		start:        start,
		hints:        hints,
		tab:          tab,
		tw:           tw,
		contIndent:   contIndent,
		wordWrap:     c.cfg.WordWrap(),
		atTokenStart: true,
	}
}

func (w *editorWrapState) newline() {
	w.sub++
	w.vcol = w.contIndent
	w.rowStart = w.contIndent
	w.rowHasContent = false
}

// tokenExceeds reports whether the unbreakable token (plus any inlay hints
// attached within it) starting at byte offset i is wider than rem cells.
func (w *editorWrapState) tokenExceeds(i, rem int) bool {
	width := 0
	hi := w.hi
	for hi < len(w.hints) && w.hints[hi].Offset < w.start+i {
		hi++
	}
	prev := w.prevRune
	hasPrev := w.hasPrev
	for j := i; j < len(w.line); {
		for hi < len(w.hints) && w.hints[hi].Offset == w.start+j {
			width += inlayHintWidth(w.hints[hi])
			if width > rem {
				return true
			}
			hi++
		}
		r, n := utf8.DecodeRune(w.line[j:])
		if isWrapSpace(r) {
			return false
		}
		_, rw := ui.Glyph(r, 0, w.tab)
		width += rw
		if width > rem {
			return true
		}
		nextPos := j + n
		if nextPos >= len(w.line) {
			return false
		}
		next, _ := utf8.DecodeRune(w.line[nextPos:])
		if shouldStartNewTokenAfter(prev, r, next, hasPrev, true) {
			return false
		}
		prev = r
		hasPrev = true
		j = nextPos
	}
	return false
}

// wrapBeforeOffset applies word wrapping before byte offset i when i starts a
// token that does not fit in the remaining width of the current visual row.
func (w *editorWrapState) wrapBeforeOffset(i int) {
	if !w.wordWrap || !w.atTokenStart || !w.rowHasContent || w.vcol <= w.rowStart || i >= len(w.line) {
		return
	}
	r, _ := utf8.DecodeRune(w.line[i:])
	if isWrapSpace(r) {
		return
	}
	if w.tokenExceeds(i, w.tw-w.vcol) {
		w.newline()
	}
}

// cursorPosAt returns the visual (sub, vcol) where a cursor at byte offset i
// sits (after wrapBeforeOffset(i) and before hints/glyphs at i).
func (w *editorWrapState) cursorPosAt(i int) (sub, vcol int) {
	sub, vcol = w.sub, w.vcol
	nextW := 0
	if w.hi < len(w.hints) && w.hints[w.hi].Offset == w.start+i {
		nextW = firstHintPieceWidth(w.hints[w.hi])
	} else {
		r, _ := utf8.DecodeRune(w.line[i:])
		if r == '\t' {
			nextW = 1
		} else {
			_, nextW = ui.Glyph(r, vcol, w.tab)
		}
	}
	if vcol >= w.tw || (vcol > w.rowStart && vcol+nextW > w.tw) {
		sub++
		vcol = w.contIndent
	}
	return sub, vcol
}

func (w *editorWrapState) advanceHint(h InlayHint) {
	if h.PaddingLeft {
		if hintRuneWrapAt(1, w.vcol, w.rowStart, w.tw) {
			w.newline()
		}
		w.vcol++
	}
	for _, r := range h.Label {
		rw := ui.RuneWidth(r)
		if hintRuneWrapAt(rw, w.vcol, w.rowStart, w.tw) {
			w.newline()
		}
		w.vcol += rw
		if !isWrapSpace(r) {
			w.rowHasContent = true
		}
	}
	if h.PaddingRight {
		if hintRuneWrapAt(1, w.vcol, w.rowStart, w.tw) {
			w.newline()
		}
		w.vcol++
	}
}

// stepGlyph wraps and places the rune at byte offset i, returning its rendered
// glyph, cell width, byte size, and the (sub, vcol) at which it was placed.
func (w *editorWrapState) stepGlyph(i int) (show [2]rune, gw, size, sub, vcol int) {
	r, n := utf8.DecodeRune(w.line[i:])
	show, gw, wrapped := glyphWrapAt(r, w.vcol, w.rowStart, w.contIndent, w.tab, w.tw)
	if wrapped {
		w.newline()
	}
	sub, vcol = w.sub, w.vcol
	w.vcol += gw
	if !isWrapSpace(r) {
		w.rowHasContent = true
	}
	nextPos := i + n
	var nextRune rune
	hasNext := false
	if nextPos < len(w.line) {
		nextRune, _ = utf8.DecodeRune(w.line[nextPos:])
		hasNext = true
	}
	w.atTokenStart = shouldStartNewTokenAfter(w.prevRune, r, nextRune, w.hasPrev, hasNext)
	w.prevRune = r
	w.hasPrev = true
	return show, gw, n, sub, vcol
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
	w := c.newEditorWrapState(c.line, start, hints, tw)
	for i := 0; i < len(c.line); {
		w.wrapBeforeOffset(i)
		for w.hi < len(w.hints) && w.hints[w.hi].Offset == start+i {
			w.advanceHint(w.hints[w.hi])
			w.hi++
		}
		_, _, n, _, _ := w.stepGlyph(i)
		i += n
	}
	if start+len(c.line) == primHead && w.vcol >= tw {
		w.newline()
	}
	for w.hi < len(w.hints) && w.hints[w.hi].Offset == start+len(c.line) {
		w.advanceHint(w.hints[w.hi])
		w.hi++
	}
	return w.sub + 1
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
	w := c.newEditorWrapState(c.line, start, hints, tw)
	for i := 0; i < len(c.line); {
		w.wrapBeforeOffset(i)
		if start+i >= off {
			sub, vcol = w.cursorPosAt(i)
			return line, sub, vcol
		}
		for w.hi < len(w.hints) && w.hints[w.hi].Offset == start+i {
			w.advanceHint(w.hints[w.hi])
			w.hi++
		}
		_, _, n, _, _ := w.stepGlyph(i)
		i += n
	}
	if w.vcol >= tw {
		w.newline()
	}
	return line, w.sub, w.vcol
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
	w := c.newEditorWrapState(c.line, start, hints, tw)
	lastOnRow := start
	hasOnRow := false
	hitHintCell := func(rw, off int, isSpace bool) (int, bool) {
		if hintRuneWrapAt(rw, w.vcol, w.rowStart, tw) {
			w.newline()
		}
		if w.sub > targetSub {
			if hasOnRow {
				return lastOnRow, true
			}
			return off, true
		}
		if w.sub == targetSub {
			if targetCol < w.vcol+rw {
				return off, true
			}
			lastOnRow, hasOnRow = off, true
		}
		w.vcol += rw
		if !isSpace {
			w.rowHasContent = true
		}
		return 0, false
	}
	for i := 0; i < len(c.line); {
		w.wrapBeforeOffset(i)
		if w.sub > targetSub {
			if hasOnRow {
				return lastOnRow
			}
			return start + i
		}
		for w.hi < len(w.hints) && w.hints[w.hi].Offset == start+i {
			h := w.hints[w.hi]
			if h.PaddingLeft {
				if off, done := hitHintCell(1, start+i, true); done {
					return off
				}
			}
			for _, hr := range h.Label {
				if off, done := hitHintCell(ui.RuneWidth(hr), start+i, isWrapSpace(hr)); done {
					return off
				}
			}
			if h.PaddingRight {
				if off, done := hitHintCell(1, start+i, true); done {
					return off
				}
			}
			w.hi++
		}
		_, gw, n, sub, vcol := w.stepGlyph(i)
		if sub > targetSub {
			if hasOnRow {
				return lastOnRow
			}
			return start + i
		}
		if sub == targetSub {
			if targetCol < vcol+gw {
				return start + i
			}
			lastOnRow, hasOnRow = start+i, true
		}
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
