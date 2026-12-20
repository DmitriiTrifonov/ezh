package core

import (
	"path/filepath"
	"strings"
	"unicode/utf8"
	"unsafe"

	"github.com/DmitriiTrifonov/ezh/internal/edit"
	"github.com/DmitriiTrifonov/ezh/internal/ui"
)

func (c *Core) isMarkdown() bool {
	switch filepath.Ext(c.doc.Name) {
	case ".md", ".MD", ".markdown", ".MARKDOWN", ".mdown", ".mkd":
		return true
	}
	return false
}

func (c *Core) toggleMarkdownPreview() {
	if !c.isMarkdown() {
		c.fail("Markdown preview is available only for .md files")
		return
	}
	c.markdownPreview = !c.markdownPreview
	c.markdownTop = 0
	c.leader = false
	c.km.Feed("<Esc>")
}

func (c *Core) markdownPreviewKey(k string) {
	if c.leader {
		c.leader = false
		c.leaderKey(k)
		return
	}
	switch k {
	case " ", "<Space>":
		c.leader = true
		c.info("leader: m Markdown source")
	case "<Esc>", "q":
		c.toggleMarkdownPreview()
	case "<Up>", "k":
		c.markdownTop = max(c.markdownTop-1, 0)
	case "<Down>", "j":
		c.markdownTop++
	case "<PgUp>", "<C-u>":
		c.markdownTop = max(c.markdownTop-c.textRows(), 0)
	case "<PgDn>", "<C-d>", "<C-f>":
		c.markdownTop += c.textRows()
	case ":":
		c.inCmd, c.cmd = true, c.cmd[:0]
	case "<C-q>":
		c.detachPrefix = true
		c.info("detach: Ctrl-q d (the session keeps running)")
	default:
		if c.detachPrefix {
			c.detachPrefix = false
			if k == "d" || k == "D" || k == "в" || k == "В" {
				c.detach = true
			}
		}
	}
}

type markdownLineSpec struct {
	text    string
	base    ui.Style
	prefix  string
	prefixS ui.Style
	repeatP bool
	x       int
	tw      int
	inline  bool
	blank   bool
	rule    bool
	fence   bool
}

func (c *Core) renderMarkdownPreview(g *ui.Grid, y0, rows int) {
	g.Fill(0, y0, g.W, rows, ' ', c.theme.Text)
	if g.W <= 0 || rows <= 0 {
		return
	}
	s := c.text()
	last := edit.LastLine(s)
	totalRows := 0
	code := false
	for line := 0; line <= last; line++ {
		spec := c.markdownLineSpec(c.markdownLine(s, line), code, g.W)
		if spec.fence {
			code = !code
		}
		totalRows += c.drawMarkdownLine(nil, spec, y0, rows, 0, 0)
	}
	c.markdownTop = min(max(c.markdownTop, 0), max(totalRows-rows, 0))
	vrow := 0
	code = false
	for line := 0; line <= last && vrow < c.markdownTop+rows; line++ {
		spec := c.markdownLineSpec(c.markdownLine(s, line), code, g.W)
		if spec.fence {
			code = !code
		}
		vrow += c.drawMarkdownLine(g, spec, y0, rows, vrow, c.markdownTop)
	}
}

func (c *Core) markdownLineSpec(text string, code bool, paneW int) markdownLineSpec {
	trimmed := strings.TrimSpace(text)
	if strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") {
		return markdownLineSpec{blank: true, fence: true}
	}
	spec := markdownLineSpec{
		text:   text,
		base:   c.theme.Text,
		x:      1,
		inline: !code,
	}
	switch {
	case code:
		spec.base = c.theme.ChatCode
	case trimmed == "":
		return markdownLineSpec{blank: true}
	case markdownHeadingLevel(text) > 0:
		level := markdownHeadingLevel(text)
		spec.text = strings.TrimSpace(text[level:])
		spec.base = c.theme.ChatHeading
		spec.base.Attr |= ui.Bold
		spec.x += max(3-level, 0)
	case strings.HasPrefix(trimmed, ">"):
		spec.text = strings.TrimSpace(strings.TrimPrefix(trimmed, ">"))
		spec.prefix = "│ "
		spec.prefixS = c.theme.StatusDim
		spec.repeatP = true
		spec.x += 2
		spec.base = c.theme.StatusDim
	case markdownHorizontalRule(trimmed):
		return markdownLineSpec{rule: true}
	case strings.HasPrefix(trimmed, "- [ ] ") || strings.HasPrefix(trimmed, "- [x] ") || strings.HasPrefix(trimmed, "- [X] "):
		spec.prefix = "☐"
		if trimmed[3] != ' ' {
			spec.prefix = "☑"
		}
		spec.prefixS = c.theme.ChatPlan
		spec.x += 2
		spec.text = trimmed[6:]
	case strings.HasPrefix(trimmed, "- ") || strings.HasPrefix(trimmed, "* ") || strings.HasPrefix(trimmed, "+ "):
		spec.prefix = "•"
		spec.prefixS = c.theme.ChatHeading
		spec.x += 2
		spec.text = trimmed[2:]
	}
	limit := paneW - 1
	if limit <= 1 {
		limit = paneW
	}
	if spec.x >= limit {
		spec.x = max(limit-1, 0)
	}
	spec.tw = max(limit-spec.x, 1)
	return spec
}

func (c *Core) markdownLine(s edit.Text, line int) string {
	c.loadLine(s, line)
	return unsafe.String(unsafe.SliceData(c.line), len(c.line))
}

func markdownHeadingLevel(s string) int {
	level := 0
	for level < len(s) && level < 6 && s[level] == '#' {
		level++
	}
	if level > 0 && level < len(s) && s[level] == ' ' {
		return level
	}
	return 0
}

func markdownHorizontalRule(s string) bool {
	if len(s) < 3 {
		return false
	}
	for i := range s {
		if s[i] != '-' && s[i] != '*' && s[i] != '_' && s[i] != ' ' {
			return false
		}
	}
	return true
}

func markdownInlineMarkerLen(s string, i int) int {
	switch {
	case s[i] == '`':
		return 1
	case strings.HasPrefix(s[i:], "**") || strings.HasPrefix(s[i:], "__"):
		return 2
	case s[i] == '*' || s[i] == '_':
		return 1
	}
	return 0
}

func markdownTokenExceeds(text string, i, rem, tab int, inline bool, prev rune, hasPrev bool) bool {
	width := 0
	for j := i; j < len(text); {
		if inline {
			if skip := markdownInlineMarkerLen(text, j); skip > 0 {
				j += skip
				continue
			}
		}
		r, n := utf8.DecodeRuneInString(text[j:])
		if isWrapSpace(r) {
			return false
		}
		_, rw := ui.Glyph(r, 0, tab)
		width += rw
		if width > rem {
			return true
		}
		nextPos := j + n
		if inline {
			for nextPos < len(text) {
				if skip := markdownInlineMarkerLen(text, nextPos); skip > 0 {
					nextPos += skip
					continue
				}
				break
			}
		}
		if nextPos >= len(text) {
			return false
		}
		next, _ := utf8.DecodeRuneInString(text[nextPos:])
		if shouldStartNewTokenAfter(prev, r, next, hasPrev, true) {
			return false
		}
		prev = r
		hasPrev = true
		j = nextPos
	}
	return false
}

func (c *Core) drawMarkdownLine(g *ui.Grid, spec markdownLineSpec, y0, rows, baseY, skip int) int {
	if spec.blank {
		return 1
	}
	if spec.rule {
		if g != nil {
			sy := baseY - skip
			if sy >= 0 && sy < rows {
				for x := 1; x < g.W-1; x++ {
					g.Set(x, y0+sy, '─', c.theme.StatusDim)
				}
			}
		}
		return 1
	}
	if g != nil && spec.prefix != "" {
		sy := baseY - skip
		if sy >= 0 && sy < rows {
			g.Text(max(spec.x-2, 0), y0+sy, g.W, spec.prefix, spec.prefixS)
		}
	}
	tab := max(c.cfg.TabWidth, 1)
	wordWrap := c.cfg.WordWrap()
	contIndent := 0
	if !spec.inline && c.cfg.SoftBreakIndent() {
		contIndent = lineBreakIndentString(spec.text, tab, spec.tw)
	}
	code, bold, italic := false, false, false
	sub, vcol, rowStart := 0, 0, 0
	rowHasContent := false
	atTokenStart := true
	var prevRune rune
	hasPrev := false
	newRow := func() {
		sub++
		vcol = contIndent
		rowStart = contIndent
		rowHasContent = false
		if g != nil && spec.prefix != "" && spec.repeatP {
			sy := baseY + sub - skip
			if sy >= 0 && sy < rows {
				g.Text(max(spec.x-2, 0), y0+sy, g.W, spec.prefix, spec.prefixS)
			}
		}
	}
	for i := 0; i < len(spec.text); {
		if spec.inline {
			switch {
			case spec.text[i] == '`':
				code = !code
				i++
				continue
			case strings.HasPrefix(spec.text[i:], "**") || strings.HasPrefix(spec.text[i:], "__"):
				bold = !bold
				i += 2
				continue
			case spec.text[i] == '*' || spec.text[i] == '_':
				italic = !italic
				i++
				continue
			}
		}
		r, size := utf8.DecodeRuneInString(spec.text[i:])
		if spec.inline && wordWrap && r == ' ' && vcol >= spec.tw {
			atTokenStart = true
			prevRune = r
			hasPrev = true
			i += size
			continue
		}
		if wordWrap && atTokenStart && rowHasContent && vcol > rowStart && !isWrapSpace(r) {
			if markdownTokenExceeds(spec.text, i, spec.tw-vcol, tab, spec.inline, prevRune, hasPrev) {
				newRow()
			}
		}
		show, w, wrapped := glyphWrapAt(r, vcol, rowStart, contIndent, tab, spec.tw)
		if wrapped {
			newRow()
			if spec.inline && wordWrap && r == ' ' {
				atTokenStart = true
				prevRune = r
				hasPrev = true
				i += size
				continue
			}
		}
		if g != nil {
			sy := baseY + sub - skip
			if sy >= 0 && sy < rows {
				style := spec.base
				if spec.inline {
					if code {
						style = c.theme.ChatCode
					}
					if bold {
						style.Attr |= ui.Bold
					}
					if italic {
						style.Attr |= ui.Italic
					}
				}
				paintGlyph(g, spec.x+vcol, y0+sy, show, w, style)
			}
		}
		vcol += w
		if !isWrapSpace(r) {
			rowHasContent = true
		}
		nextPos := i + size
		if spec.inline {
			for nextPos < len(spec.text) {
				if skipLen := markdownInlineMarkerLen(spec.text, nextPos); skipLen > 0 {
					nextPos += skipLen
					continue
				}
				break
			}
		}
		var nextRune rune
		hasNext := false
		if nextPos < len(spec.text) {
			nextRune, _ = utf8.DecodeRuneInString(spec.text[nextPos:])
			hasNext = true
		}
		atTokenStart = shouldStartNewTokenAfter(prevRune, r, nextRune, hasPrev, hasNext)
		prevRune = r
		hasPrev = true
		i += size
	}
	return sub + 1
}

func paintGlyph(g *ui.Grid, x, y int, show [2]rune, w int, st ui.Style) {
	if x >= g.W {
		return
	}
	if x+w > g.W {
		for k := x; k < g.W; k++ {
			g.Set(k, y, ' ', st)
		}
		return
	}
	g.Set(x, y, show[0], st)
	for k := 1; k < w; k++ {
		ch := rune(0)
		if show[1] != 0 && k == 1 {
			ch = show[1]
		} else if show[0] == ' ' {
			ch = ' '
		}
		g.Set(x+k, y, ch, st)
	}
}
