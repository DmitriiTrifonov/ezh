package core

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/DmitriiTrifonov/ezh/internal/edit"
	"github.com/DmitriiTrifonov/ezh/internal/ui"
)

// structurePanelID is the tile id of the structure/outline tool window.
const structurePanelID = "structure"

// crumbSep is the cell separator between breadcrumb segments.
const crumbSep = " › "

// OutlineSymbol is one declaration of the structure tile, converted from the
// language server's documentSymbol response. Line and column are 0-based
// UTF-16 positions, exactly as LSP reports them; the tile converts them when
// it jumps.
type OutlineSymbol struct {
	Name      string
	Kind      string
	Path      string
	Line      int
	Col       int
	EndLine   int
	EndCol    int
	Container string // immediate enclosing symbol name, "" at top level
}

// structureNode places one symbol in the outline tree. The server returns
// symbols in pre-order with the container name of each symbol, so the tree is
// rebuilt with a stack instead of re-parsing the hierarchy.
type structureNode struct {
	sym     int
	depth   int
	parent  int
	hasKids bool
}

// structureRow is one visible row of the flattened outline. Rows are
// recomputed when symbols, the filter or collapse state change, so rendering
// only reads them.
type structureRow struct {
	node      int
	depth     int
	container bool
	open      bool
	nameW     int // display width of the name, precomputed for the render path
	tagW      int // display width of the kind tag
}

// crumb is one breadcrumb segment. sym is the symbol index it jumps to, -1
// for the file segment (which opens the symbol picker instead).
type crumb struct {
	label string
	sym   int
}

// crumbHit is the editor-local cell range of one breadcrumb segment.
type crumbHit struct {
	start, end int
	sym        int
}

type structureState struct {
	symbols    []OutlineSymbol
	path       string
	version    uint64
	nodes      []structureNode
	anc        [][]int // ancestor symbol indices per symbol, outermost first
	rows       []structureRow
	matched    []bool // filter match flags, reused while filtering
	collapsed  map[string]bool
	filter     string
	filtering  bool
	statusLine string
	selected   int // selected row index
	top        int
	active     int // symbol containing the cursor, -1 when none
	crumbs     []crumb
	crumbHits  []crumbHit
	crumbW     int    // editor width the crumbs were last built for
	crumbPath  string // doc path the crumbs were last built for
	stack      []int
}

// structureOpen reports whether the outline tile is docked.
func (c *Core) structureOpen() bool { return c.terminalIndex(structurePanelID) >= 0 }

// structureFocused reports whether the structure tile has keyboard focus.
func (c *Core) structureFocused() bool { return c.terminal.id == structurePanelID }

// structureRows is the number of rows visible in the structure tile.
func (c *Core) structureRows() int {
	if index := c.terminalIndex(structurePanelID); index >= 0 {
		_, _, _, h := c.terminalRect(index)
		return max(h-1, 1)
	}
	return max(c.h-3, 1)
}

// showStructurePanel docks the outline tile and refreshes its symbols.
func (c *Core) showStructurePanel() {
	c.showPanel(terminalState{id: structurePanelID, title: "Structure", kind: panelStructure, status: " STRUCTURE "})
	c.structure.selected = 0
	c.structure.top = 0
	c.updateStructureStatus()
	c.rebuildStructureTree()
	c.rebuildStructureRows()
	c.clampStructureSelection()
	c.requestStructure()
}

func (c *Core) updateStructureStatus() {
	st := &c.structure
	switch {
	case st.filtering:
		st.statusLine = " FILTER /" + st.filter + " "
	case st.filter != "":
		st.statusLine = " STRUCTURE /" + st.filter + " "
	default:
		st.statusLine = " STRUCTURE "
	}
}

func (c *Core) structureStatusLine() string {
	if c.structure.statusLine == "" {
		return " STRUCTURE "
	}
	return c.structure.statusLine
}

// requestStructure queues an optional documentSymbol refresh. It stays quiet
// when no language server can answer and when nothing shows the data, so it
// is safe to call on every save and tab switch.
func (c *Core) requestStructure() {
	if c.doc.Path == "" {
		return
	}
	if !c.structureOpen() && !c.cfg.Breadcrumbs {
		return
	}
	s := c.text()
	c.queueBackgroundLSP(LSPRequest{
		Kind: LSPStructureSymbols, Path: c.doc.Path, Text: s.String(), Version: c.doc.buf.Version(),
	})
}

// ShowStructureSymbols stores the document symbols of the active buffer. A
// response for another file or an older buffer version is dropped.
func (c *Core) ShowStructureSymbols(path string, version uint64, symbols []OutlineSymbol) {
	if path != c.doc.Path || version != c.doc.buf.Version() {
		return
	}
	st := &c.structure
	st.symbols = append(st.symbols[:0], symbols...)
	st.path, st.version = path, version
	st.active = -1
	if st.collapsed == nil {
		st.collapsed = make(map[string]bool)
	}
	c.rebuildStructureTree()
	c.rebuildStructureRows()
	c.clampStructureSelection()
	c.trackStructure()
}

// structureKeyOf identifies a node for the collapsed map: name plus position.
func structureKeyOf(sym *OutlineSymbol) string {
	return fmt.Sprintf("%s\x00%d:%d", sym.Name, sym.Line, sym.Col)
}

// rebuildStructureTree rebuilds the outline tree and the ancestor chains from
// the flat, pre-order symbol list. It allocates; it never runs per frame.
func (c *Core) rebuildStructureTree() {
	st := &c.structure
	st.nodes = st.nodes[:0]
	for i := range st.anc {
		st.anc[i] = st.anc[i][:0]
	}
	st.anc = st.anc[:0]
	stack := st.stack[:0]
	for i := range st.symbols {
		sym := &st.symbols[i]
		depth, parent := 0, -1
		if sym.Container != "" {
			for len(stack) > 0 {
				top := st.nodes[stack[len(stack)-1]]
				if st.symbols[top.sym].Name == sym.Container {
					break
				}
				stack = stack[:len(stack)-1]
			}
			if len(stack) > 0 {
				parent = stack[len(stack)-1]
				depth = len(stack)
				st.nodes[parent].hasKids = true
			}
		}
		st.nodes = append(st.nodes, structureNode{sym: i, depth: depth, parent: parent})
		var chain []int
		for p := parent; p >= 0; p = st.nodes[p].parent {
			chain = append(chain, st.nodes[p].sym)
		}
		// chain is innermost-first; the breadcrumbs want outermost-first.
		for l, r := 0, len(chain)-1; l < r; l, r = l+1, r-1 {
			chain[l], chain[r] = chain[r], chain[l]
		}
		st.anc = append(st.anc, chain)
		stack = append(stack, len(st.nodes)-1)
	}
	st.stack = stack
}

// rebuildStructureRows flattens the visible tree into rows. With an active
// filter every match and its ancestors show, expanded.
func (c *Core) rebuildStructureRows() {
	st := &c.structure
	st.rows = st.rows[:0]
	n := len(st.nodes)
	filter := strings.ToLower(strings.TrimSpace(st.filter))
	if filter == "" {
		for i := range st.nodes {
			if !c.structureNodeVisible(i) {
				continue
			}
			node := &st.nodes[i]
			sym := &st.symbols[node.sym]
			st.rows = append(st.rows, structureRow{
				node: i, depth: node.depth, container: node.hasKids,
				open:  !st.collapsed[structureKeyOf(sym)],
				nameW: ui.TextWidth(sym.Name),
				tagW:  ui.TextWidth(structureKindTag(sym.Kind)),
			})
		}
		return
	}
	if cap(st.matched) < n {
		st.matched = make([]bool, n)
	}
	st.matched = st.matched[:n]
	for i := range st.matched {
		st.matched[i] = false
	}
	for i := range st.nodes {
		if strings.Contains(strings.ToLower(st.symbols[st.nodes[i].sym].Name), filter) {
			st.matched[i] = true
		}
	}
	for i := n - 1; i >= 0; i-- {
		if st.matched[i] && st.nodes[i].parent >= 0 {
			st.matched[st.nodes[i].parent] = true
		}
	}
	for i := range st.nodes {
		if !st.matched[i] {
			continue
		}
		node := &st.nodes[i]
		sym := &st.symbols[node.sym]
		st.rows = append(st.rows, structureRow{
			node: i, depth: node.depth, container: node.hasKids, open: true,
			nameW: ui.TextWidth(sym.Name),
			tagW:  ui.TextWidth(structureKindTag(sym.Kind)),
		})
	}
}

// structureNodeVisible reports whether every ancestor of the node is open.
func (c *Core) structureNodeVisible(i int) bool {
	st := &c.structure
	for p := st.nodes[i].parent; p >= 0; p = st.nodes[p].parent {
		sym := &st.symbols[st.nodes[p].sym]
		if st.collapsed[structureKeyOf(sym)] {
			return false
		}
	}
	return true
}

// structureKindTag maps LSP symbol kind names to the short tags shown at the
// right of each row.
func structureKindTag(kind string) string {
	switch kind {
	case "function", "constructor":
		return "fn"
	case "method":
		return "m"
	case "class", "struct", "interface", "enum", "namespace", "module", "package", "type parameter":
		return "type"
	case "constant":
		return "const"
	case "field", "property":
		return "field"
	case "variable":
		return "var"
	}
	return kind
}

func (c *Core) clampStructureSelection() {
	st := &c.structure
	st.selected = min(max(st.selected, 0), max(len(st.rows)-1, 0))
	st.top = min(max(st.top, 0), max(len(st.rows)-1, 0))
}

// structureKey handles keys while the structure tile is focused.
func (c *Core) structureKey(key string) {
	st := &c.structure
	if st.filtering {
		switch {
		case key == "<Esc>":
			st.filtering, st.filter = false, ""
			c.updateStructureStatus()
			c.rebuildStructureRows()
			c.clampStructureSelection()
		case key == "<CR>":
			st.filtering = false
			c.updateStructureStatus()
		case key == "<BS>" || key == "<C-h>":
			if len(st.filter) > 0 {
				_, size := utf8.DecodeLastRuneInString(st.filter)
				st.filter = st.filter[:len(st.filter)-size]
				c.updateStructureStatus()
				c.rebuildStructureRows()
				c.clampStructureSelection()
			}
		case key == "<Space>":
			st.filter += " "
			c.updateStructureStatus()
			c.rebuildStructureRows()
			c.clampStructureSelection()
		default:
			r, size := utf8.DecodeRuneInString(key)
			if size == len(key) && unicode.IsPrint(r) {
				st.filter += key
				c.updateStructureStatus()
				c.rebuildStructureRows()
				c.clampStructureSelection()
			}
		}
		return
	}
	switch key {
	case "<Esc>", "<F10>":
		c.FocusEditor()
	case "j", "<Down>":
		c.structureMove(1)
	case "k", "<Up>":
		c.structureMove(-1)
	case "<PgDn>":
		c.structureMove(c.structureRows())
	case "<PgUp>":
		c.structureMove(-c.structureRows())
	case "<CR>":
		c.structureActivate()
	case "l", "<Tab>":
		c.structureToggle()
	case "h":
		c.structureCollapseOrParent()
	case "/":
		st.filtering = true
		c.updateStructureStatus()
	case "r":
		c.requestStructure()
		c.info("structure: refreshing")
	case "q":
		c.collapseTerminal(structurePanelID)
	}
}

func (c *Core) structureMove(delta int) {
	if len(c.structure.rows) == 0 {
		return
	}
	c.structure.selected = min(max(c.structure.selected+delta, 0), len(c.structure.rows)-1)
	rows := c.structureRows()
	if c.structure.selected < c.structure.top {
		c.structure.top = c.structure.selected
	}
	if c.structure.selected >= c.structure.top+rows {
		c.structure.top = c.structure.selected - rows + 1
	}
}

// structureActivate jumps to the selected symbol. Focus stays on the tile so
// the outline can be walked with j/k and Enter.
func (c *Core) structureActivate() {
	st := &c.structure
	if st.selected < 0 || st.selected >= len(st.rows) {
		return
	}
	row := &st.rows[st.selected]
	c.structureJump(st.nodes[row.node].sym)
}

// structureJump reveals the symbol with the given index, opening its file in
// a new tab when needed.
func (c *Core) structureJump(symIdx int) {
	st := &c.structure
	if symIdx < 0 || symIdx >= len(st.symbols) {
		return
	}
	sym := &st.symbols[symIdx]
	if sym.Path == "" {
		return
	}
	if err := c.RevealPath(sym.Path, sym.Line+1, sym.Col+1); err != nil {
		c.fail(err.Error())
		return
	}
	c.trackStructure()
}

// structureToggle collapses or expands the selected container.
func (c *Core) structureToggle() {
	st := &c.structure
	if st.selected < 0 || st.selected >= len(st.rows) {
		return
	}
	node := &st.nodes[st.rows[st.selected].node]
	if !node.hasKids {
		return
	}
	key := structureKeyOf(&st.symbols[node.sym])
	if st.collapsed[key] {
		delete(st.collapsed, key)
	} else {
		st.collapsed[key] = true
	}
	c.rebuildStructureRows()
	c.clampStructureSelection()
}

// structureCollapseOrParent collapses the selected container or, when it is
// already collapsed (or a leaf), moves to the parent row.
func (c *Core) structureCollapseOrParent() {
	st := &c.structure
	if st.selected < 0 || st.selected >= len(st.rows) {
		return
	}
	row := &st.rows[st.selected]
	node := &st.nodes[row.node]
	if node.hasKids && row.open {
		c.structureToggle()
		return
	}
	if node.parent >= 0 {
		for i := range st.rows {
			if st.rows[i].node == node.parent {
				c.structure.selected = i
				c.structureMove(0)
				return
			}
		}
	}
}

// trackStructure updates the symbol containing the cursor and the breadcrumb
// segments. follow() calls it on every cursor move; it scans the cached
// symbol list and never talks to a language server.
func (c *Core) trackStructure() {
	st := &c.structure
	if st.path != "" && st.path != c.doc.Path {
		st.path, st.version = "", 0
		st.symbols = st.symbols[:0]
		st.nodes = st.nodes[:0]
		st.rows = st.rows[:0]
		st.anc = st.anc[:0]
		st.active = -1
		c.rebuildCrumbs()
		return
	}
	active := -1
	if len(st.symbols) > 0 && st.path == c.doc.Path {
		s := c.text()
		line := edit.LineOf(s, c.primary().Head)
		for i := len(st.symbols) - 1; i >= 0; i-- {
			sym := &st.symbols[i]
			if sym.Line <= line && line <= sym.EndLine {
				active = i
				break
			}
		}
	}
	prev := st.active
	if active != prev {
		st.active = active
		if active >= 0 {
			c.structureRevealActive()
		}
	}
	if c.cfg.Breadcrumbs && (active != prev || st.crumbPath != c.doc.Path || st.crumbW != c.editorWidth() || len(st.crumbs) == 0) {
		c.rebuildCrumbs()
	}
}

// structureRevealActive selects and scrolls to the row of the symbol under
// the cursor when the tile is visible.
func (c *Core) structureRevealActive() {
	st := &c.structure
	if !c.structureOpen() || st.active < 0 {
		return
	}
	for i := range st.rows {
		if st.nodes[st.rows[i].node].sym == st.active {
			st.selected = i
			rows := c.structureRows()
			if i < st.top {
				st.top = i
			}
			if i >= st.top+rows {
				st.top = i - rows + 1
			}
			return
		}
	}
}

// breadcrumbRows is the height of the breadcrumb bar above the editor. It is
// 0 when the bar is off or the editor is split, because the structure tile
// tracks the active document only.
func (c *Core) breadcrumbRows() int {
	if !c.cfg.Breadcrumbs || c.splitValid() {
		return 0
	}
	return 1
}

// rebuildCrumbs rebuilds the breadcrumb segments and their click ranges for
// the active symbol. It allocates only when the cursor crosses a symbol
// boundary or the editor is resized.
func (c *Core) rebuildCrumbs() {
	st := &c.structure
	st.crumbs = st.crumbs[:0]
	st.crumbHits = st.crumbHits[:0]
	st.crumbW = c.editorWidth()
	st.crumbPath = c.doc.Path
	if !c.cfg.Breadcrumbs || c.splitValid() {
		return
	}
	name := c.doc.short()
	st.crumbs = append(st.crumbs, crumb{label: name, sym: -1})
	if st.active >= 0 && st.active < len(st.symbols) {
		for _, a := range st.anc[st.active] {
			if a >= 0 && a < len(st.symbols) {
				st.crumbs = append(st.crumbs, crumb{label: st.symbols[a].Name, sym: a})
			}
		}
		st.crumbs = append(st.crumbs, crumb{label: st.symbols[st.active].Name, sym: st.active})
	}
	// Drop leading segments until the path fits the editor width.
	sepW := ui.TextWidth(crumbSep)
	total := 1
	for i, seg := range st.crumbs {
		if i > 0 {
			total += sepW
		}
		total += ui.TextWidth(seg.label)
	}
	for total > st.crumbW-2 && len(st.crumbs) > 2 {
		total -= sepW + ui.TextWidth(st.crumbs[0].label)
		st.crumbs = st.crumbs[1:]
	}
	x := 1
	for i := range st.crumbs {
		if i > 0 {
			x += sepW
		}
		start := x
		x += ui.TextWidth(st.crumbs[i].label)
		st.crumbHits = append(st.crumbHits, crumbHit{start: start, end: x, sym: st.crumbs[i].sym})
	}
}

// renderBreadcrumbs draws the breadcrumb bar on the row below the tab strip.
// It runs on the render path and must not allocate.
func (c *Core) renderBreadcrumbs(g *ui.Grid) {
	st := &c.structure
	if len(st.crumbs) == 0 {
		return
	}
	y := c.tabRows()
	g.Fill(0, y, g.W, 1, ' ', c.theme.Status)
	x := 1
	last := len(st.crumbs) - 1
	for i := range st.crumbs {
		if i > 0 {
			x = g.Text(x, y, g.W, crumbSep, c.theme.StatusDim)
		}
		style := c.theme.StatusDim
		if i == last {
			style = c.theme.Status
		}
		x = g.Text(x, y, g.W, st.crumbs[i].label, style)
	}
}

// crumbAt returns the symbol index of the breadcrumb segment at editor-local
// cell x of the breadcrumb row, if any. sym is -1 for the file segment.
func (c *Core) crumbAt(x int) (int, bool) {
	for _, hit := range c.structure.crumbHits {
		if x >= hit.start && x < hit.end {
			return hit.sym, true
		}
	}
	return 0, false
}

// structureTileMouse handles clicks and the wheel inside the structure tile.
func (c *Core) structureTileMouse(panel *terminalState, x, y, w, h int, m Mouse) {
	st := &c.structure
	if m.Action == Press || m.Action == Context {
		c.FocusTerminal(panel.id)
	}
	switch m.Action {
	case WheelUp:
		st.top = max(st.top-wheelStep, 0)
	case WheelDown:
		st.top = min(st.top+wheelStep, max(len(st.rows)-1, 0))
	case Press:
		row := m.Y - y
		index := st.top + row
		if row < 0 || row >= max(h-1, 0) || index < 0 || index >= len(st.rows) {
			return
		}
		st.selected = index
		node := &st.nodes[st.rows[index].node]
		if node.hasKids && m.X-x < 3+node.depth*2 {
			c.structureToggle()
			return
		}
		c.structureJump(st.nodes[st.rows[index].node].sym)
	}
}

// renderStructureTile draws the outline inside the tile content rect. It runs
// on the render path and must not allocate: rows, widths and styles are
// precomputed.
func (c *Core) renderStructureTile(g *ui.Grid, x, y, w, h int, focused bool) {
	st := &c.structure
	if len(st.rows) == 0 {
		msg := "No symbols"
		if st.filter != "" {
			msg = "No matches"
		}
		g.Text(x+1, y, x+w, msg, c.theme.StatusDim)
		return
	}
	for row := 0; row < h; row++ {
		index := st.top + row
		if index >= len(st.rows) {
			break
		}
		r := &st.rows[index]
		sym := &st.symbols[st.nodes[r.node].sym]
		style := c.theme.Text
		if index == st.selected {
			style = c.theme.Selection
			if focused {
				style.Attr |= ui.Reverse
			}
		}
		g.Fill(x, y+row, w, 1, ' ', style)
		cx := x + 1
		for i := 0; i < r.depth*2; i++ {
			g.Set(cx+i, y+row, ' ', style)
		}
		cx += r.depth * 2
		if r.container {
			marker := "▸ "
			if r.open {
				marker = "▾ "
			}
			cx = g.Text(cx, y+row, x+w, marker, style)
		} else {
			cx = g.Text(cx, y+row, x+w, "  ", style)
		}
		nameStyle := style
		if st.nodes[r.node].sym == st.active {
			nameStyle = c.theme.GutterCur
			if index == st.selected && focused {
				nameStyle.Attr |= ui.Reverse
			}
		}
		cx = g.Text(cx, y+row, x+w, sym.Name, nameStyle)
		tag := structureKindTag(sym.Kind)
		tagX := x + w - 1 - r.tagW
		if tagX > cx {
			g.Text(tagX, y+row, x+w, tag, c.theme.StatusDim)
		}
	}
}
