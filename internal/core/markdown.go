package core

import (
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
	"unsafe"

	"github.com/DmitriiTrifonov/ezh/internal/edit"
	"github.com/DmitriiTrifonov/ezh/internal/ui"
)

type markdownAlign uint8

const (
	mdAlignLeft markdownAlign = iota
	mdAlignCenter
	mdAlignRight
)

type markdownCell struct {
	x     int32
	ch    rune
	style ui.Style
	link  int32 // -1 if not a link, else index into markdownCache.links
}

type markdownRow struct {
	start int
	end   int
}

type markdownLink struct {
	target string
	row    int // first visual row where this link is rendered (-1 until emitted)
}

type markdownHeading struct {
	slug string
	row  int // visual row in preview
	line int // 0-based logical line in source buffer
}

type markdownCache struct {
	doc         *Doc
	version     uint64
	width       int
	tabWidth    int
	wordWrap    bool
	breakIndent bool

	rows     []markdownRow
	cells    []markdownCell
	links    []markdownLink
	headings []markdownHeading
}

type mdGlyph struct {
	r     rune
	style ui.Style
	link  int32
}

type mdWrappedLine struct {
	start int
	end   int
	width int
}

type markdownTable struct {
	header  []string
	aligns  []markdownAlign
	body    [][]string
	endLine int
}

// TakeOpenURL returns a pending external URL to open in the client's browser.
func (c *Core) TakeOpenURL() (string, bool) {
	if !c.hasOpenURL {
		return "", false
	}
	u := c.openURLReq
	c.openURLReq = ""
	c.hasOpenURL = false
	return u, true
}

func (c *Core) openURL(u string) {
	c.openURLReq = u
	c.hasOpenURL = true
}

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
	c.markdownFocusLink = 0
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
	case "<Tab>":
		c.cycleMarkdownLink(1)
	case "<S-Tab>":
		c.cycleMarkdownLink(-1)
	case "<CR>":
		c.activateFocusedMarkdownLink()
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

func (c *Core) cycleMarkdownLink(delta int) {
	cache := c.ensureMarkdownCache(c.editorWidth())
	n := len(cache.links)
	if n == 0 {
		c.markdownFocusLink = 0
		c.info("no links in document")
		return
	}
	idx := 0
	if c.markdownFocusLink <= 0 {
		if delta < 0 {
			idx = n - 1
		}
	} else {
		idx = (c.markdownFocusLink - 1 + delta) % n
		if idx < 0 {
			idx += n
		}
	}
	c.markdownFocusLink = idx + 1
	link := cache.links[idx]
	rows := max(c.textRows(), 1)
	if link.row >= 0 {
		if link.row < c.markdownTop {
			c.markdownTop = link.row
		} else if link.row >= c.markdownTop+rows {
			c.markdownTop = max(link.row-rows+1, 0)
		}
	}
	c.info("link: " + link.target)
}

func (c *Core) activateFocusedMarkdownLink() {
	if c.markdownFocusLink <= 0 {
		return
	}
	cache := c.ensureMarkdownCache(c.editorWidth())
	idx := c.markdownFocusLink - 1
	if idx < 0 || idx >= len(cache.links) {
		c.markdownFocusLink = 0
		return
	}
	c.activateMarkdownLink(cache.links[idx].target)
}

func (c *Core) markdownPreviewClick(relX, localY int) bool {
	relY := localY - c.tabRows() - c.breadcrumbRows()
	rows := c.textRows()
	if relX < 0 || relY < 0 || relY >= rows {
		return false
	}
	cache := c.ensureMarkdownCache(c.editorWidth())
	c.markdownTop = min(max(c.markdownTop, 0), max(len(cache.rows)-rows, 0))
	rowIdx := c.markdownTop + relY
	if rowIdx < 0 || rowIdx >= len(cache.rows) {
		return true
	}
	row := cache.rows[rowIdx]
	for _, cell := range cache.cells[row.start:row.end] {
		if int(cell.x) == relX && cell.link >= 0 && int(cell.link) < len(cache.links) {
			c.activateMarkdownLink(cache.links[cell.link].target)
			return true
		}
	}
	return true
}

func (c *Core) activeMarkdownCache() *markdownCache {
	if c.activeTab >= 0 && c.activeTab < len(c.tabs) {
		return &c.tabs[c.activeTab].mdCache
	}
	return &c.markdownFallbackCache
}

func (c *Core) ensureMarkdownCache(paneW int) *markdownCache {
	cache := c.activeMarkdownCache()
	if paneW <= 0 {
		cache.rows = cache.rows[:0]
		cache.cells = cache.cells[:0]
		cache.links = cache.links[:0]
		cache.headings = cache.headings[:0]
		cache.doc = c.doc
		cache.version = c.doc.buf.Version()
		cache.width = paneW
		return cache
	}
	tab := max(c.cfg.TabWidth, 1)
	wordWrap := c.cfg.WordWrap()
	breakIndent := c.cfg.SoftBreakIndent()
	ver := c.doc.buf.Version()
	if cache.doc == c.doc &&
		cache.version == ver &&
		cache.width == paneW &&
		cache.tabWidth == tab &&
		cache.wordWrap == wordWrap &&
		cache.breakIndent == breakIndent {
		return cache
	}
	c.buildMarkdownCache(cache, paneW, tab, wordWrap, breakIndent)
	cache.doc = c.doc
	cache.version = ver
	cache.width = paneW
	cache.tabWidth = tab
	cache.wordWrap = wordWrap
	cache.breakIndent = breakIndent
	return cache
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
	cache := c.ensureMarkdownCache(g.W)
	c.markdownTop = min(max(c.markdownTop, 0), max(len(cache.rows)-rows, 0))
	if c.markdownFocusLink > len(cache.links) {
		c.markdownFocusLink = 0
	}
	focusIdx := c.markdownFocusLink - 1
	for sy := 0; sy < rows; sy++ {
		rowIdx := c.markdownTop + sy
		if rowIdx >= len(cache.rows) {
			break
		}
		row := cache.rows[rowIdx]
		for _, cell := range cache.cells[row.start:row.end] {
			st := cell.style
			if focusIdx >= 0 && int(cell.link) == focusIdx {
				st.Attr |= ui.Reverse
			}
			g.Set(int(cell.x), y0+sy, cell.ch, st)
		}
	}
}

func (c *Core) buildMarkdownCache(cache *markdownCache, paneW, tab int, wordWrap, breakIndent bool) {
	cache.rows = cache.rows[:0]
	cache.cells = cache.cells[:0]
	cache.links = cache.links[:0]
	cache.headings = cache.headings[:0]

	s := c.text()
	last := edit.LastLine(s)

	// Pass 1: collect reference link definitions ([id]: url "title") outside code fences.
	var refDefs map[string]string
	code := false
	for line := 0; line <= last; line++ {
		raw := c.markdownLine(s, line)
		trimmed := strings.TrimSpace(raw)
		if strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") {
			code = !code
			continue
		}
		if code {
			continue
		}
		if key, dest, ok := parseMarkdownRefDef(trimmed); ok {
			if refDefs == nil {
				refDefs = make(map[string]string)
			}
			key = strings.Clone(key)
			if _, exists := refDefs[key]; !exists {
				refDefs[key] = strings.Clone(dest)
			}
		}
	}

	// Pass 2: lay out blocks, tables, headings, inline formatting and links.
	var slugCounts map[string]int
	code = false
	for line := 0; line <= last; {
		raw := string(c.markdownLineBytes(s, line))
		trimmed := strings.TrimSpace(raw)
		if strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") {
			code = !code
			appendMarkdownEmptyRow(cache)
			line++
			continue
		}
		if !code {
			if _, _, ok := parseMarkdownRefDef(trimmed); ok {
				line++
				continue
			}
			if tbl, ok := c.parseMarkdownTable(s, line, last, raw); ok {
				c.layoutMarkdownTable(cache, tbl, refDefs, paneW, tab, wordWrap)
				line = tbl.endLine + 1
				continue
			}
		}

		spec := c.markdownLineSpec(raw, code, paneW)
		isHeading := !code && markdownHeadingLevel(raw) > 0
		headingRow := len(cache.rows)
		glyphs := c.emitMarkdownSpec(cache, spec, refDefs, paneW, tab, wordWrap, breakIndent)
		if isHeading {
			baseSlug := markdownHeadingSlugFromGlyphs(glyphs)
			if baseSlug != "" {
				if slugCounts == nil {
					slugCounts = make(map[string]int)
				}
				slug := baseSlug
				if count := slugCounts[baseSlug]; count > 0 {
					slug = baseSlug + "-" + strconv.Itoa(count)
				}
				slugCounts[baseSlug]++
				cache.headings = append(cache.headings, markdownHeading{
					slug: slug,
					row:  headingRow,
					line: line,
				})
			}
		}
		line++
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

func (c *Core) markdownLineBytes(s edit.Text, line int) []byte {
	c.loadLine(s, line)
	return c.line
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
	count := 0
	var marker byte
	for i := range s {
		b := s[i]
		if b == ' ' || b == '\t' {
			continue
		}
		if b != '-' && b != '*' && b != '_' {
			return false
		}
		if marker == 0 {
			marker = b
		} else if b != marker {
			return false
		}
		count++
	}
	return count >= 3
}

func appendMarkdownEmptyRow(cache *markdownCache) {
	pos := len(cache.cells)
	cache.rows = append(cache.rows, markdownRow{start: pos, end: pos})
}

func emitMarkdownCell(cache *markdownCache, rowIdx, x, limit int, ch rune, st ui.Style, link int32) {
	if x < 0 || x >= limit {
		return
	}
	cache.cells = append(cache.cells, markdownCell{
		x:     int32(x),
		ch:    ch,
		style: st,
		link:  link,
	})
	if link >= 0 && int(link) < len(cache.links) && cache.links[link].row < 0 {
		cache.links[link].row = rowIdx
	}
}

func emitMarkdownGlyph(cache *markdownCache, rowIdx, x, limit int, show [2]rune, w int, st ui.Style, link int32) {
	if x < 0 || x >= limit {
		return
	}
	if x+w > limit {
		for k := x; k < limit; k++ {
			emitMarkdownCell(cache, rowIdx, k, limit, ' ', st, link)
		}
		return
	}
	emitMarkdownCell(cache, rowIdx, x, limit, show[0], st, link)
	for k := 1; k < w; k++ {
		ch := rune(0)
		if show[1] != 0 && k == 1 {
			ch = show[1]
		} else if show[0] == ' ' {
			ch = ' '
		}
		emitMarkdownCell(cache, rowIdx, x+k, limit, ch, st, link)
	}
}

func emitMarkdownText(cache *markdownCache, rowIdx, x, limit int, s string, st ui.Style) int {
	for _, r := range s {
		w := ui.RuneWidth(r)
		if w == 0 {
			continue
		}
		if x+w > limit {
			break
		}
		emitMarkdownCell(cache, rowIdx, x, limit, r, st, -1)
		for k := 1; k < w; k++ {
			emitMarkdownCell(cache, rowIdx, x+k, limit, 0, st, -1)
		}
		x += w
	}
	return x
}

func (c *Core) emitMarkdownSpec(cache *markdownCache, spec markdownLineSpec, refDefs map[string]string, paneW, tab int, wordWrap, breakIndent bool) []mdGlyph {
	if spec.blank {
		appendMarkdownEmptyRow(cache)
		return nil
	}
	if spec.rule {
		rowIdx := len(cache.rows)
		start := len(cache.cells)
		for x := 1; x < paneW-1; x++ {
			emitMarkdownCell(cache, rowIdx, x, paneW, '─', c.theme.StatusDim, -1)
		}
		cache.rows = append(cache.rows, markdownRow{start: start, end: len(cache.cells)})
		return nil
	}

	var glyphs []mdGlyph
	if spec.inline {
		glyphs = c.parseMarkdownInline(spec.text, spec.base, refDefs, cache, -1, false, false)
	} else {
		glyphs = make([]mdGlyph, 0, len(spec.text))
		for _, r := range spec.text {
			glyphs = append(glyphs, mdGlyph{r: r, style: spec.base, link: -1})
		}
	}

	contIndent := 0
	if !spec.inline && breakIndent {
		contIndent = lineBreakIndentString(spec.text, tab, spec.tw)
	}

	rowIdx := len(cache.rows)
	rowStartCell := len(cache.cells)
	if spec.prefix != "" {
		emitMarkdownText(cache, rowIdx, max(spec.x-2, 0), paneW, spec.prefix, spec.prefixS)
	}

	vcol, rowStartCol := 0, 0
	rowHasContent := false
	atTokenStart := true
	var prevRune rune
	hasPrev := false

	finishAndNewRow := func() {
		cache.rows = append(cache.rows, markdownRow{start: rowStartCell, end: len(cache.cells)})
		rowIdx = len(cache.rows)
		rowStartCell = len(cache.cells)
		vcol = contIndent
		rowStartCol = contIndent
		rowHasContent = false
		if spec.prefix != "" && spec.repeatP {
			emitMarkdownText(cache, rowIdx, max(spec.x-2, 0), paneW, spec.prefix, spec.prefixS)
		}
	}

	for i := 0; i < len(glyphs); i++ {
		gl := glyphs[i]
		r := gl.r
		if spec.inline && wordWrap && r == ' ' && vcol >= spec.tw {
			atTokenStart = true
			prevRune = r
			hasPrev = true
			continue
		}
		if wordWrap && atTokenStart && rowHasContent && vcol > rowStartCol && !isWrapSpace(r) {
			if mdGlyphTokenExceeds(glyphs, i, spec.tw-vcol, tab, prevRune, hasPrev) {
				finishAndNewRow()
			}
		}
		show, w, wrapped := glyphWrapAt(r, vcol, rowStartCol, contIndent, tab, spec.tw)
		if wrapped {
			finishAndNewRow()
			if spec.inline && wordWrap && r == ' ' {
				atTokenStart = true
				prevRune = r
				hasPrev = true
				continue
			}
		}
		emitMarkdownGlyph(cache, rowIdx, spec.x+vcol, paneW, show, w, gl.style, gl.link)
		vcol += w
		if !isWrapSpace(r) {
			rowHasContent = true
		}
		var nextRune rune
		hasNext := false
		if i+1 < len(glyphs) {
			nextRune = glyphs[i+1].r
			hasNext = true
		}
		atTokenStart = shouldStartNewTokenAfter(prevRune, r, nextRune, hasPrev, hasNext)
		prevRune = r
		hasPrev = true
	}
	cache.rows = append(cache.rows, markdownRow{start: rowStartCell, end: len(cache.cells)})
	return glyphs
}

func mdGlyphTokenExceeds(glyphs []mdGlyph, i, rem, tab int, prev rune, hasPrev bool) bool {
	width := 0
	for j := i; j < len(glyphs); j++ {
		r := glyphs[j].r
		if isWrapSpace(r) {
			return false
		}
		_, rw := ui.Glyph(r, 0, tab)
		width += rw
		if width > rem {
			return true
		}
		if j+1 >= len(glyphs) {
			return false
		}
		next := glyphs[j+1].r
		if shouldStartNewTokenAfter(prev, r, next, hasPrev, true) {
			return false
		}
		prev = r
		hasPrev = true
	}
	return false
}

func glyphsDisplayWidth(glyphs []mdGlyph, tab int) int {
	col := 0
	for _, gl := range glyphs {
		_, w := ui.Glyph(gl.r, col, tab)
		col += w
	}
	return col
}

func wrapTableCellGlyphs(glyphs []mdGlyph, colW, tab int, wordWrap bool) []mdWrappedLine {
	if colW < 1 {
		colW = 1
	}
	if len(glyphs) == 0 {
		return []mdWrappedLine{{start: 0, end: 0, width: 0}}
	}
	var out []mdWrappedLine
	lineStart := 0
	vcol := 0
	rowHasContent := false
	atTokenStart := true
	var prevRune rune
	hasPrev := false

	trimLineEnd := func(start, end int) (int, int) {
		for end > start && glyphs[end-1].r == ' ' {
			end--
		}
		return end, glyphsDisplayWidth(glyphs[start:end], tab)
	}

	for i := 0; i < len(glyphs); i++ {
		r := glyphs[i].r
		if wordWrap && r == ' ' && vcol >= colW {
			end, w := trimLineEnd(lineStart, i)
			out = append(out, mdWrappedLine{start: lineStart, end: end, width: w})
			lineStart = i + 1
			vcol = 0
			rowHasContent = false
			atTokenStart = true
			prevRune = r
			hasPrev = true
			continue
		}
		if wordWrap && atTokenStart && rowHasContent && vcol > 0 && !isWrapSpace(r) {
			if mdGlyphTokenExceeds(glyphs, i, colW-vcol, tab, prevRune, hasPrev) {
				end, w := trimLineEnd(lineStart, i)
				out = append(out, mdWrappedLine{start: lineStart, end: end, width: w})
				lineStart = i
				vcol = 0
				rowHasContent = false
			}
		}
		_, w, wrapped := glyphWrapAt(r, vcol, 0, 0, tab, colW)
		if wrapped {
			end, lw := trimLineEnd(lineStart, i)
			out = append(out, mdWrappedLine{start: lineStart, end: end, width: lw})
			if wordWrap && r == ' ' {
				lineStart = i + 1
				vcol = 0
				rowHasContent = false
				atTokenStart = true
				prevRune = r
				hasPrev = true
				continue
			}
			lineStart = i
			vcol = 0
			rowHasContent = false
			_, w = ui.Glyph(r, 0, tab)
		}
		vcol += w
		if !isWrapSpace(r) {
			rowHasContent = true
		}
		var nextRune rune
		hasNext := false
		if i+1 < len(glyphs) {
			nextRune = glyphs[i+1].r
			hasNext = true
		}
		atTokenStart = shouldStartNewTokenAfter(prevRune, r, nextRune, hasPrev, hasNext)
		prevRune = r
		hasPrev = true
	}
	if lineStart < len(glyphs) || len(out) == 0 {
		end, w := trimLineEnd(lineStart, len(glyphs))
		out = append(out, mdWrappedLine{start: lineStart, end: end, width: w})
	}
	return out
}

// --- Markdown Tables ---

func (c *Core) parseMarkdownTable(s edit.Text, startLine, lastLine int, headerRaw string) (markdownTable, bool) {
	if startLine+1 > lastLine {
		return markdownTable{}, false
	}
	headerTrim := strings.TrimSpace(headerRaw)
	if headerTrim == "" || markdownHeadingLevel(headerRaw) > 0 || strings.HasPrefix(headerTrim, ">") || markdownHorizontalRule(headerTrim) {
		return markdownTable{}, false
	}
	delimRaw := string(c.markdownLineBytes(s, startLine+1))
	aligns, ok := parseTableDelimiter(delimRaw)
	if !ok {
		return markdownTable{}, false
	}
	headerCells, hasPipe := splitTableCells(headerRaw)
	if !hasPipe && len(aligns) == 1 {
		return markdownTable{}, false
	}
	if len(headerCells) != len(aligns) {
		return markdownTable{}, false
	}
	tbl := markdownTable{
		header:  headerCells,
		aligns:  aligns,
		endLine: startLine + 1,
	}
	numCols := len(aligns)
	for line := startLine + 2; line <= lastLine; line++ {
		raw := string(c.markdownLineBytes(s, line))
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" ||
			strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") ||
			markdownHeadingLevel(raw) > 0 ||
			strings.HasPrefix(trimmed, ">") ||
			markdownHorizontalRule(trimmed) {
			break
		}
		if _, _, isRef := parseMarkdownRefDef(trimmed); isRef {
			break
		}
		cells, rowHasPipe := splitTableCells(raw)
		if !rowHasPipe {
			break
		}
		if len(cells) < numCols {
			for len(cells) < numCols {
				cells = append(cells, "")
			}
		} else if len(cells) > numCols {
			cells = cells[:numCols]
		}
		tbl.body = append(tbl.body, cells)
		tbl.endLine = line
	}
	return tbl, true
}

func parseTableDelimiter(raw string) ([]markdownAlign, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || !strings.Contains(trimmed, "|") {
		return nil, false
	}
	cells, _ := splitTableCells(trimmed)
	if len(cells) == 0 {
		return nil, false
	}
	aligns := make([]markdownAlign, len(cells))
	for i, cell := range cells {
		c := strings.TrimSpace(cell)
		if len(c) == 0 {
			return nil, false
		}
		left := c[0] == ':'
		if left {
			c = c[1:]
		}
		right := len(c) > 0 && c[len(c)-1] == ':'
		if right {
			c = c[:len(c)-1]
		}
		if len(c) == 0 {
			return nil, false
		}
		for j := 0; j < len(c); j++ {
			if c[j] != '-' {
				return nil, false
			}
		}
		switch {
		case left && right:
			aligns[i] = mdAlignCenter
		case right:
			aligns[i] = mdAlignRight
		default:
			aligns[i] = mdAlignLeft
		}
	}
	return aligns, true
}

func splitTableCells(raw string) ([]string, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return nil, false
	}
	hasPipe := false
	// Check for unescaped pipes outside inline code spans.
	var cells []string
	// Strip optional leading pipe.
	if strings.HasPrefix(s, "|") {
		hasPipe = true
		s = s[1:]
	}
	// Strip optional trailing unescaped pipe.
	if len(s) > 0 && s[len(s)-1] == '|' {
		slashes := 0
		for i := len(s) - 2; i >= 0 && s[i] == '\\'; i-- {
			slashes++
		}
		if slashes%2 == 0 {
			hasPipe = true
			s = s[:len(s)-1]
		}
	}
	var cur strings.Builder
	inCode := 0
	for i := 0; i < len(s); {
		if s[i] == '\\' && i+1 < len(s) && s[i+1] == '|' {
			cur.WriteByte('|')
			i += 2
			continue
		}
		if s[i] == '`' {
			ticks := 0
			for i+ticks < len(s) && s[i+ticks] == '`' {
				ticks++
			}
			if inCode == 0 {
				inCode = ticks
			} else if ticks == inCode {
				inCode = 0
			}
			cur.WriteString(s[i : i+ticks])
			i += ticks
			continue
		}
		if s[i] == '|' && inCode == 0 {
			hasPipe = true
			cells = append(cells, strings.TrimSpace(cur.String()))
			cur.Reset()
			i++
			continue
		}
		cur.WriteByte(s[i])
		i++
	}
	cells = append(cells, strings.TrimSpace(cur.String()))
	return cells, hasPipe
}

func (c *Core) layoutMarkdownTable(cache *markdownCache, tbl markdownTable, refDefs map[string]string, paneW, tab int, wordWrap bool) {
	numCols := len(tbl.aligns)
	if numCols == 0 || paneW <= 0 {
		return
	}
	headerBase := c.theme.ChatHeading
	headerBase.Attr |= ui.Bold
	borderStyle := ui.Style{Fg: c.theme.StatusDim.Fg}

	headerGlyphs := make([][]mdGlyph, numCols)
	natW := make([]int, numCols)
	for j := 0; j < numCols; j++ {
		headerGlyphs[j] = c.parseMarkdownInline(tbl.header[j], headerBase, refDefs, cache, -1, false, false)
		natW[j] = max(glyphsDisplayWidth(headerGlyphs[j], tab), 1)
	}

	bodyGlyphs := make([][][]mdGlyph, len(tbl.body))
	for ri, row := range tbl.body {
		bodyGlyphs[ri] = make([][]mdGlyph, numCols)
		for j := 0; j < numCols; j++ {
			bodyGlyphs[ri][j] = c.parseMarkdownInline(row[j], c.theme.Text, refDefs, cache, -1, false, false)
			if w := glyphsDisplayWidth(bodyGlyphs[ri][j], tab); w > natW[j] {
				natW[j] = w
			}
		}
	}

	startX := 1
	maxW := paneW - 2
	if paneW <= 2 {
		startX = 0
		maxW = paneW
	}
	pad := 1
	if maxW < 4*numCols+1 {
		pad = 0
	}
	overhead := (2*pad+1)*numCols + 1
	avail := max(maxW-overhead, numCols)

	colW := make([]int, numCols)
	total := 0
	for j := 0; j < numCols; j++ {
		colW[j] = natW[j]
		total += colW[j]
	}
	// Water-fill shrink: narrow the widest columns first so short columns stay intact.
	for total > avail {
		maxIdx := -1
		for j := 0; j < numCols; j++ {
			if colW[j] > 1 && (maxIdx < 0 || colW[j] > colW[maxIdx]) {
				maxIdx = j
			}
		}
		if maxIdx < 0 {
			break
		}
		colW[maxIdx]--
		total--
	}

	headerWrapped := make([][]mdWrappedLine, numCols)
	headerHeight := 1
	for j := 0; j < numCols; j++ {
		headerWrapped[j] = wrapTableCellGlyphs(headerGlyphs[j], colW[j], tab, wordWrap)
		if len(headerWrapped[j]) > headerHeight {
			headerHeight = len(headerWrapped[j])
		}
	}

	bodyWrapped := make([][][]mdWrappedLine, len(bodyGlyphs))
	bodyHeights := make([]int, len(bodyGlyphs))
	hasWrappedBody := false
	for ri, row := range bodyGlyphs {
		bodyWrapped[ri] = make([][]mdWrappedLine, numCols)
		h := 1
		for j := 0; j < numCols; j++ {
			bodyWrapped[ri][j] = wrapTableCellGlyphs(row[j], colW[j], tab, wordWrap)
			if len(bodyWrapped[ri][j]) > h {
				h = len(bodyWrapped[ri][j])
			}
		}
		bodyHeights[ri] = h
		if h > 1 {
			hasWrappedBody = true
		}
	}

	emitRule := func(left, mid, right rune) {
		rowIdx := len(cache.rows)
		start := len(cache.cells)
		x := startX
		emitMarkdownCell(cache, rowIdx, x, paneW, left, borderStyle, -1)
		x++
		for j := 0; j < numCols; j++ {
			span := colW[j] + 2*pad
			for k := 0; k < span; k++ {
				emitMarkdownCell(cache, rowIdx, x, paneW, '─', borderStyle, -1)
				x++
			}
			sep := mid
			if j == numCols-1 {
				sep = right
			}
			emitMarkdownCell(cache, rowIdx, x, paneW, sep, borderStyle, -1)
			x++
		}
		cache.rows = append(cache.rows, markdownRow{start: start, end: len(cache.cells)})
	}

	emitDataRow := func(rowGlyphs [][]mdGlyph, wrapped [][]mdWrappedLine, height int) {
		for sr := 0; sr < height; sr++ {
			rowIdx := len(cache.rows)
			start := len(cache.cells)
			x := startX
			emitMarkdownCell(cache, rowIdx, x, paneW, '│', borderStyle, -1)
			x++
			for j := 0; j < numCols; j++ {
				cellLeft := x + pad
				cellLimit := min(cellLeft+colW[j], paneW)
				if sr < len(wrapped[j]) {
					wl := wrapped[j][sr]
					leftPad := 0
					if rem := colW[j] - wl.width; rem > 0 {
						switch tbl.aligns[j] {
						case mdAlignRight:
							leftPad = rem
						case mdAlignCenter:
							leftPad = rem / 2
						}
					}
					cx := cellLeft + leftPad
					vcol := 0
					for _, gl := range rowGlyphs[j][wl.start:wl.end] {
						show, w := ui.Glyph(gl.r, vcol, tab)
						if cx >= cellLimit {
							break
						}
						emitMarkdownGlyph(cache, rowIdx, cx, cellLimit, show, w, gl.style, gl.link)
						cx += w
						vcol += w
					}
				}
				x += colW[j] + 2*pad
				emitMarkdownCell(cache, rowIdx, x, paneW, '│', borderStyle, -1)
				x++
			}
			cache.rows = append(cache.rows, markdownRow{start: start, end: len(cache.cells)})
		}
	}

	emitRule('┌', '┬', '┐')
	emitDataRow(headerGlyphs, headerWrapped, headerHeight)
	if len(bodyGlyphs) > 0 {
		emitRule('├', '┼', '┤')
		for ri := range bodyGlyphs {
			if ri > 0 && hasWrappedBody {
				emitRule('├', '┼', '┤')
			}
			emitDataRow(bodyGlyphs[ri], bodyWrapped[ri], bodyHeights[ri])
		}
	}
	emitRule('└', '┴', '┘')
}

// --- Inline Markdown & Link Parsing ---

func (c *Core) resolveInlineStyle(base ui.Style, bold, italic, code bool, linkIdx int32) ui.Style {
	st := base
	if code {
		st = c.theme.ChatCode
	}
	if linkIdx >= 0 {
		st.Fg = c.theme.DiagnosticInfo.Fg
		st.Attr |= ui.Underline
	}
	if bold {
		st.Attr |= ui.Bold
	}
	if italic {
		st.Attr |= ui.Italic
	}
	return st
}

func (c *Core) parseMarkdownInline(text string, base ui.Style, refDefs map[string]string, cache *markdownCache, linkIdx int32, bold, italic bool) []mdGlyph {
	out := make([]mdGlyph, 0, len(text))
	for i := 0; i < len(text); {
		// Backslash escapes for ASCII punctuation.
		if text[i] == '\\' && i+1 < len(text) && isMarkdownEscapable(text[i+1]) {
			out = append(out, mdGlyph{
				r:     rune(text[i+1]),
				style: c.resolveInlineStyle(base, bold, italic, false, linkIdx),
				link:  linkIdx,
			})
			i += 2
			continue
		}

		// Inline code span (`...` or ``...``).
		if text[i] == '`' {
			ticks := 0
			for i+ticks < len(text) && text[i+ticks] == '`' {
				ticks++
			}
			if closePos := findClosingBackticks(text, i+ticks, ticks); closePos >= 0 {
				inner := text[i+ticks : closePos]
				if len(inner) >= 2 && inner[0] == ' ' && inner[len(inner)-1] == ' ' && strings.TrimSpace(inner) != "" {
					inner = inner[1 : len(inner)-1]
				}
				st := c.resolveInlineStyle(base, bold, italic, true, linkIdx)
				for _, r := range inner {
					out = append(out, mdGlyph{r: r, style: st, link: linkIdx})
				}
				i = closePos + ticks
				continue
			}
			st := c.resolveInlineStyle(base, bold, italic, false, linkIdx)
			for k := 0; k < ticks; k++ {
				out = append(out, mdGlyph{r: '`', style: st, link: linkIdx})
			}
			i += ticks
			continue
		}

		// Image ![alt](src) or ![alt][ref].
		if text[i] == '!' && i+1 < len(text) && text[i+1] == '[' {
			if label, dest, nextPos, ok := parseMarkdownBracketLink(text, i+1, refDefs); ok {
				display := label
				if display == "" {
					display = dest
				}
				imgBase := base
				if linkIdx < 0 {
					imgBase = ui.Style{Fg: c.theme.StatusDim.Fg, Attr: ui.Italic}
				}
				out = append(out, c.parseMarkdownInline(display, imgBase, refDefs, cache, linkIdx, bold, italic)...)
				i = nextPos
				continue
			}
		}

		// Links [label](dest), [label][ref], [label][], [ref].
		if linkIdx < 0 && text[i] == '[' {
			if label, dest, nextPos, ok := parseMarkdownBracketLink(text, i, refDefs); ok {
				newIdx := int32(len(cache.links))
				cache.links = append(cache.links, markdownLink{target: dest, row: -1})
				display := label
				if display == "" {
					display = dest
				}
				out = append(out, c.parseMarkdownInline(display, base, refDefs, cache, newIdx, bold, italic)...)
				i = nextPos
				continue
			}
		}

		// Autolinks <https://...>, <http://...>, <mailto:...>.
		if linkIdx < 0 && text[i] == '<' {
			if dest, display, nextPos, ok := parseMarkdownAutolink(text, i); ok {
				newIdx := int32(len(cache.links))
				cache.links = append(cache.links, markdownLink{target: dest, row: -1})
				st := c.resolveInlineStyle(base, bold, italic, false, newIdx)
				for _, r := range display {
					out = append(out, mdGlyph{r: r, style: st, link: newIdx})
				}
				i = nextPos
				continue
			}
		}

		// Bare URLs (http://..., https://..., file://...).
		if linkIdx < 0 && hasBareURLPrefix(text[i:]) && !prevIsIdent(text, i) {
			if dest, nextPos, ok := parseMarkdownBareURL(text, i); ok {
				newIdx := int32(len(cache.links))
				cache.links = append(cache.links, markdownLink{target: dest, row: -1})
				st := c.resolveInlineStyle(base, bold, italic, false, newIdx)
				for _, r := range dest {
					out = append(out, mdGlyph{r: r, style: st, link: newIdx})
				}
				i = nextPos
				continue
			}
		}

		// Bold (** or __).
		if strings.HasPrefix(text[i:], "**") {
			if bold || hasClosingMarkdownDelim(text, i+2, "**", false) {
				bold = !bold
				i += 2
				continue
			}
		}
		if strings.HasPrefix(text[i:], "__") {
			if bold && !nextIsIdent(text, i+2) {
				bold = false
				i += 2
				continue
			}
			if !bold && !prevIsIdent(text, i) && hasClosingMarkdownDelim(text, i+2, "__", true) {
				bold = true
				i += 2
				continue
			}
		}

		// Italic (* or _).
		if text[i] == '*' && !strings.HasPrefix(text[i:], "**") {
			if italic || hasClosingMarkdownDelim(text, i+1, "*", false) {
				italic = !italic
				i++
				continue
			}
		}
		if text[i] == '_' && !strings.HasPrefix(text[i:], "__") {
			if italic && !nextIsIdent(text, i+1) {
				italic = false
				i++
				continue
			}
			if !italic && !prevIsIdent(text, i) && hasClosingMarkdownDelim(text, i+1, "_", true) {
				italic = true
				i++
				continue
			}
		}

		r, size := utf8.DecodeRuneInString(text[i:])
		out = append(out, mdGlyph{
			r:     r,
			style: c.resolveInlineStyle(base, bold, italic, false, linkIdx),
			link:  linkIdx,
		})
		i += size
	}
	return out
}

func isMarkdownEscapable(b byte) bool {
	return (b >= '!' && b <= '/') || (b >= ':' && b <= '@') || (b >= '[' && b <= '`') || (b >= '{' && b <= '~')
}

func prevIsIdent(s string, i int) bool {
	if i <= 0 {
		return false
	}
	r, _ := utf8.DecodeLastRuneInString(s[:i])
	return unicode.IsLetter(r) || unicode.IsDigit(r)
}

func nextIsIdent(s string, i int) bool {
	if i >= len(s) {
		return false
	}
	r, _ := utf8.DecodeRuneInString(s[i:])
	return unicode.IsLetter(r) || unicode.IsDigit(r)
}

func findClosingBackticks(s string, from, ticks int) int {
	for i := from; i < len(s); {
		if s[i] == '`' {
			n := 0
			for i+n < len(s) && s[i+n] == '`' {
				n++
			}
			if n == ticks {
				return i
			}
			i += n
			continue
		}
		i++
	}
	return -1
}

func hasClosingMarkdownDelim(s string, from int, delim string, boundary bool) bool {
	if from >= len(s) {
		return false
	}
	for i := from; i < len(s); {
		if s[i] == '\\' && i+1 < len(s) {
			i += 2
			continue
		}
		if s[i] == '`' {
			ticks := 0
			for i+ticks < len(s) && s[i+ticks] == '`' {
				ticks++
			}
			if closePos := findClosingBackticks(s, i+ticks, ticks); closePos >= 0 {
				i = closePos + ticks
				continue
			}
			i += ticks
			continue
		}
		if strings.HasPrefix(s[i:], delim) {
			// Don't match "**" when looking for "*".
			if len(delim) == 1 && i+1 < len(s) && s[i+1] == delim[0] {
				i += 2
				continue
			}
			if !boundary || !nextIsIdent(s, i+len(delim)) {
				return i > from
			}
		}
		i++
	}
	return false
}

func parseMarkdownBracketLink(text string, open int, refDefs map[string]string) (label, dest string, nextPos int, ok bool) {
	if open >= len(text) || text[open] != '[' {
		return "", "", 0, false
	}
	depth := 1
	closeBracket := -1
	for i := open + 1; i < len(text); {
		if text[i] == '\\' && i+1 < len(text) {
			i += 2
			continue
		}
		if text[i] == '`' {
			ticks := 0
			for i+ticks < len(text) && text[i+ticks] == '`' {
				ticks++
			}
			if closeCode := findClosingBackticks(text, i+ticks, ticks); closeCode >= 0 {
				i = closeCode + ticks
				continue
			}
			i += ticks
			continue
		}
		if text[i] == '[' {
			depth++
		} else if text[i] == ']' {
			depth--
			if depth == 0 {
				closeBracket = i
				break
			}
		}
		i++
	}
	if closeBracket < 0 {
		return "", "", 0, false
	}
	label = text[open+1 : closeBracket]

	// Inline destination: [label](dest "optional title")
	if closeBracket+1 < len(text) && text[closeBracket+1] == '(' {
		if d, end, ok := parseMarkdownLinkDest(text, closeBracket+2); ok {
			return label, d, end, true
		}
	}

	// Reference destination: [label][ref] or [label][]
	if len(refDefs) > 0 && closeBracket+1 < len(text) && text[closeBracket+1] == '[' {
		closeRef := -1
		for i := closeBracket + 2; i < len(text); i++ {
			if text[i] == '\\' && i+1 < len(text) {
				i++
				continue
			}
			if text[i] == ']' {
				closeRef = i
				break
			}
		}
		if closeRef >= 0 {
			ref := text[closeBracket+2 : closeRef]
			if ref == "" {
				ref = label
			}
			if d, found := refDefs[normalizeMarkdownRefKey(ref)]; found {
				return label, d, closeRef + 1, true
			}
		}
	}

	// Shortcut reference: [ref]
	if len(refDefs) > 0 {
		if d, found := refDefs[normalizeMarkdownRefKey(label)]; found {
			return label, d, closeBracket + 1, true
		}
	}

	return "", "", 0, false
}

func parseMarkdownLinkDest(text string, start int) (dest string, nextPos int, ok bool) {
	i := start
	for i < len(text) && (text[i] == ' ' || text[i] == '\t') {
		i++
	}
	if i >= len(text) || text[i] == ')' {
		return "", 0, false
	}
	var b strings.Builder
	if text[i] == '<' {
		i++
		for i < len(text) && text[i] != '>' {
			if text[i] == '\\' && i+1 < len(text) && isMarkdownEscapable(text[i+1]) {
				b.WriteByte(text[i+1])
				i += 2
				continue
			}
			b.WriteByte(text[i])
			i++
		}
		if i >= len(text) || text[i] != '>' {
			return "", 0, false
		}
		i++
	} else {
		parens := 0
		for i < len(text) {
			ch := text[i]
			if ch == '\\' && i+1 < len(text) && isMarkdownEscapable(text[i+1]) {
				b.WriteByte(text[i+1])
				i += 2
				continue
			}
			if ch == ' ' || ch == '\t' {
				break
			}
			if ch == '(' {
				parens++
				b.WriteByte(ch)
				i++
				continue
			}
			if ch == ')' {
				if parens == 0 {
					break
				}
				parens--
				b.WriteByte(ch)
				i++
				continue
			}
			b.WriteByte(ch)
			i++
		}
	}

	for i < len(text) && (text[i] == ' ' || text[i] == '\t') {
		i++
	}
	// Optional title ("...", '...', or (...)).
	if i < len(text) && (text[i] == '"' || text[i] == '\'' || text[i] == '(') {
		endQuote := text[i]
		if endQuote == '(' {
			endQuote = ')'
		}
		i++
		for i < len(text) && text[i] != endQuote {
			if text[i] == '\\' && i+1 < len(text) {
				i += 2
				continue
			}
			i++
		}
		if i >= len(text) || text[i] != endQuote {
			return "", 0, false
		}
		i++
		for i < len(text) && (text[i] == ' ' || text[i] == '\t') {
			i++
		}
	}
	if i >= len(text) || text[i] != ')' {
		return "", 0, false
	}
	dest = strings.TrimSpace(b.String())
	if dest == "" {
		return "", 0, false
	}
	return dest, i + 1, true
}

func parseMarkdownAutolink(text string, start int) (dest, display string, nextPos int, ok bool) {
	end := strings.IndexByte(text[start+1:], '>')
	if end < 0 {
		return "", "", 0, false
	}
	inner := text[start+1 : start+1+end]
	if inner == "" || strings.ContainsAny(inner, " \t<") {
		return "", "", 0, false
	}
	lower := strings.ToLower(inner)
	switch {
	case strings.HasPrefix(lower, "http://"), strings.HasPrefix(lower, "https://"), strings.HasPrefix(lower, "file://"):
		return inner, inner, start + end + 2, true
	case strings.HasPrefix(lower, "mailto:"):
		return inner, strings.TrimPrefix(inner, inner[:7]), start + end + 2, true
	}
	return "", "", 0, false
}

func hasBareURLPrefix(s string) bool {
	return strings.HasPrefix(s, "https://") || strings.HasPrefix(s, "http://") || strings.HasPrefix(s, "file://")
}

func parseMarkdownBareURL(text string, start int) (dest string, nextPos int, ok bool) {
	i := start
	for i < len(text) && text[i] != ' ' && text[i] != '\t' && text[i] != '<' && text[i] != '>' && text[i] != '"' && text[i] != '\'' {
		i++
	}
	end := i
	// Trim trailing punctuation that is usually sentence syntax, keeping balanced parens.
	for end > start {
		last := text[end-1]
		switch last {
		case '.', ',', ';', ':', '!', '?':
			end--
		case ')':
			if strings.Count(text[start:end], ")") > strings.Count(text[start:end], "(") {
				end--
				continue
			}
			return text[start:end], end, end > start
		case ']':
			if strings.Count(text[start:end], "]") > strings.Count(text[start:end], "[") {
				end--
				continue
			}
			return text[start:end], end, end > start
		default:
			return text[start:end], end, end > start
		}
	}
	return "", 0, false
}

func parseMarkdownRefDef(trimmed string) (key, dest string, ok bool) {
	if !strings.HasPrefix(trimmed, "[") {
		return "", "", false
	}
	closeIdx := strings.Index(trimmed, "]:")
	if closeIdx <= 1 {
		return "", "", false
	}
	rawKey := trimmed[1:closeIdx]
	if strings.ContainsAny(rawKey, "[]") {
		return "", "", false
	}
	rest := strings.TrimSpace(trimmed[closeIdx+2:])
	if rest == "" {
		return "", "", false
	}
	if strings.HasPrefix(rest, "<") {
		end := strings.IndexByte(rest[1:], '>')
		if end <= 0 {
			return "", "", false
		}
		dest = rest[1 : 1+end]
	} else {
		fields := strings.Fields(rest)
		if len(fields) == 0 {
			return "", "", false
		}
		dest = fields[0]
	}
	if dest == "" {
		return "", "", false
	}
	return normalizeMarkdownRefKey(rawKey), dest, true
}

func normalizeMarkdownRefKey(s string) string {
	return strings.ToLower(strings.Join(strings.Fields(s), " "))
}

func markdownHeadingSlugFromGlyphs(glyphs []mdGlyph) string {
	var b strings.Builder
	for _, gl := range glyphs {
		r := unicode.ToLower(gl.r)
		switch {
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			b.WriteRune(r)
		case r == '-' || r == ' ':
			b.WriteByte('-')
		case r == '_':
			b.WriteRune('_')
		}
	}
	return strings.Trim(b.String(), "-")
}

// --- Link Activation & Repository File Resolution ---

func isExternalURL(target string) bool {
	lower := strings.ToLower(strings.TrimSpace(target))
	return strings.HasPrefix(lower, "http://") ||
		strings.HasPrefix(lower, "https://") ||
		strings.HasPrefix(lower, "mailto:")
}

func (c *Core) activateMarkdownLink(rawTarget string) {
	target := strings.TrimSpace(rawTarget)
	if target == "" {
		return
	}
	if isExternalURL(target) {
		c.openURL(target)
		c.info("opening " + target)
		return
	}
	if strings.HasPrefix(target, "#") {
		c.jumpMarkdownHeading(target[1:])
		return
	}
	c.openMarkdownRepoLink(target, true)
}

func (c *Core) jumpMarkdownHeading(rawSlug string) bool {
	slug := strings.TrimSpace(rawSlug)
	if unescaped, err := url.PathUnescape(slug); err == nil {
		slug = unescaped
	}
	slug = strings.ToLower(slug)
	cache := c.ensureMarkdownCache(c.editorWidth())
	for _, h := range cache.headings {
		if h.slug == slug {
			if c.markdownPreview {
				c.markdownTop = h.row
			} else {
				_ = c.Reveal(h.line+1, 1)
			}
			c.info("jumped to #" + slug)
			return true
		}
	}
	c.fail("heading not found: #" + rawSlug)
	return false
}

func (c *Core) markdownRepoRoot() string {
	if c.git.root != "" {
		return filepath.Clean(c.git.root)
	}
	if c.project.root == "" {
		c.initProject()
	}
	if c.project.root != "" {
		return filepath.Clean(c.project.root)
	}
	if c.doc != nil && c.doc.Path != "" {
		return filepath.Dir(c.doc.Path)
	}
	if wd, err := os.Getwd(); err == nil {
		return filepath.Clean(wd)
	}
	return ""
}

func (c *Core) openMarkdownRepoLink(rawTarget string, preferPreview bool) bool {
	pathPart, fragment, line, col := splitMarkdownLinkTarget(rawTarget)
	isFileURL := false
	if strings.HasPrefix(strings.ToLower(pathPart), "file://") {
		isFileURL = true
		if u, err := url.Parse(pathPart); err == nil && u.Path != "" {
			pathPart = u.Path
		} else {
			pathPart = strings.TrimPrefix(pathPart, "file://")
		}
	}
	if unescaped, err := url.PathUnescape(pathPart); err == nil {
		pathPart = unescaped
	}
	if pathPart == "" {
		if fragment != "" && preferPreview {
			c.jumpMarkdownHeading(fragment)
		}
		return false
	}

	root := c.markdownRepoRoot()
	resolved, outside, ok := c.resolveRepoLinkPath(pathPart, root, isFileURL)
	if !ok {
		if outside {
			c.fail("link target is outside the repository: " + rawTarget)
		} else {
			c.fail("link target not found: " + rawTarget)
		}
		return false
	}

	fi, err := os.Stat(resolved)
	if err != nil {
		c.fail("link target not found: " + rawTarget)
		return false
	}
	if fi.IsDir() {
		c.openMarkdownDir(resolved)
		return false
	}

	wasOpen := false
	for _, t := range c.tabs {
		if t.doc.Path == resolved {
			wasOpen = true
			break
		}
	}
	if err := c.openTab(resolved); err != nil {
		c.fail("open link: " + err.Error())
		return false
	}
	if line > 0 {
		c.markdownPreview = false
		c.markdownFocusLink = 0
		if err := c.Reveal(line, max(col, 1)); err != nil {
			c.fail(err.Error())
			return true
		}
		c.info("opened " + c.doc.short())
		return true
	}
	if c.isMarkdown() {
		if preferPreview && !wasOpen {
			c.markdownPreview = true
			c.markdownTop = 0
			c.markdownFocusLink = 0
		}
		if fragment != "" {
			if c.jumpMarkdownHeading(fragment) {
				return true
			}
		}
	}
	c.info("opened " + c.doc.short())
	return true
}

func (c *Core) openMarkdownDir(dir string) {
	if c.project.root == "" {
		c.initProject()
	}
	target := filepath.Clean(dir)
	if c.project.root != "" && !c.projectLocalPath(target) {
		if rr, err := filepath.EvalSymlinks(c.project.root); err == nil {
			if rt, err := filepath.EvalSymlinks(target); err == nil {
				if rel, err := filepath.Rel(rr, rt); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
					target = filepath.Join(c.project.root, rel)
				}
			}
		}
	}
	if c.project.expanded == nil {
		c.project.expanded = map[string]bool{}
	}
	c.expandProjectAncestors(target)
	c.project.expanded[target] = true
	c.showProjectPanel()
	c.projectSelectPath(target)
	c.info("opened directory " + c.projectRelPath(target))
}

func (c *Core) resolveRepoLinkPath(pathPart, root string, isFileURL bool) (resolved string, outside bool, ok bool) {
	var candidates []string
	switch {
	case isFileURL:
		candidates = append(candidates, filepath.Clean(filepath.FromSlash(pathPart)))
	case strings.HasPrefix(pathPart, "/"):
		if root != "" {
			// GitHub-style repo-root-relative link: /docs/ARCHITECTURE.md
			candidates = append(candidates, filepath.Join(root, filepath.FromSlash(strings.TrimPrefix(pathPart, "/"))))
		}
		candidates = append(candidates, filepath.Clean(filepath.FromSlash(pathPart)))
	default:
		rel := filepath.FromSlash(pathPart)
		if c.doc != nil && c.doc.Path != "" {
			candidates = append(candidates, filepath.Join(filepath.Dir(c.doc.Path), rel))
		}
		if root != "" {
			rootCand := filepath.Join(root, rel)
			if len(candidates) == 0 || candidates[0] != rootCand {
				candidates = append(candidates, rootCand)
			}
		}
	}

	sawOutside := false
	for _, cand := range candidates {
		abs, err := filepath.Abs(cand)
		if err != nil {
			continue
		}
		if root != "" && !pathWithinDir(root, abs) {
			sawOutside = true
			continue
		}
		if _, err := os.Stat(abs); err == nil {
			return abs, false, true
		}
	}
	return "", sawOutside, false
}

func pathWithinDir(root, target string) bool {
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return false
	}
	absTarget, err := filepath.Abs(target)
	if err != nil {
		return false
	}
	if rel, err := filepath.Rel(absRoot, absTarget); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		// Also verify symlink resolution when the target exists so symlinks cannot escape the repo.
		if rr, err1 := filepath.EvalSymlinks(absRoot); err1 == nil {
			if rt, err2 := filepath.EvalSymlinks(absTarget); err2 == nil {
				r2, err3 := filepath.Rel(rr, rt)
				return err3 == nil && r2 != ".." && !strings.HasPrefix(r2, ".."+string(filepath.Separator))
			}
		}
		return true
	}
	if rr, err1 := filepath.EvalSymlinks(absRoot); err1 == nil {
		if rt, err2 := filepath.EvalSymlinks(absTarget); err2 == nil {
			r2, err3 := filepath.Rel(rr, rt)
			return err3 == nil && r2 != ".." && !strings.HasPrefix(r2, ".."+string(filepath.Separator))
		}
	}
	return false
}

func splitMarkdownLinkTarget(raw string) (pathPart, fragment string, line, col int) {
	s := strings.TrimSpace(raw)
	if idx := strings.IndexByte(s, '#'); idx >= 0 {
		fragment = s[idx+1:]
		s = s[:idx]
		if l, c, ok := parseLineFragment(fragment); ok {
			line, col = l, c
			fragment = ""
		}
	}
	if idx := strings.IndexByte(s, '?'); idx >= 0 {
		s = s[:idx]
	}
	if line == 0 && !strings.HasPrefix(strings.ToLower(s), "file://") {
		if p, l, c, ok := splitColonLineCol(s); ok {
			s, line, col = p, l, c
		}
	}
	return s, fragment, line, col
}

// parseLineFragment parses GitHub-style line fragments such as L42, L42-L50, L42C5.
func parseLineFragment(frag string) (line, col int, ok bool) {
	if len(frag) < 2 || (frag[0] != 'L' && frag[0] != 'l') {
		return 0, 0, false
	}
	rest := frag[1:]
	if dash := strings.IndexByte(rest, '-'); dash >= 0 {
		rest = rest[:dash]
	}
	colPart := ""
	if cIdx := strings.IndexAny(rest, "Cc"); cIdx >= 0 {
		colPart = rest[cIdx+1:]
		rest = rest[:cIdx]
	}
	l, err := strconv.Atoi(rest)
	if err != nil || l <= 0 {
		return 0, 0, false
	}
	col = 1
	if colPart != "" {
		if cv, err := strconv.Atoi(colPart); err == nil && cv > 0 {
			col = cv
		}
	}
	return l, col, true
}

func splitColonLineCol(s string) (path string, line, col int, ok bool) {
	last := strings.LastIndexByte(s, ':')
	if last <= 0 || last+1 >= len(s) {
		return "", 0, 0, false
	}
	n1, err := strconv.Atoi(s[last+1:])
	if err != nil || n1 <= 0 {
		return "", 0, 0, false
	}
	before := s[:last]
	if prev := strings.LastIndexByte(before, ':'); prev > 0 && prev+1 < len(before) {
		if n0, err := strconv.Atoi(before[prev+1:]); err == nil && n0 > 0 {
			return before[:prev], n0, n1, true
		}
	}
	return before, n1, 1, true
}
