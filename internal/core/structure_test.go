package core

import (
	"strings"
	"testing"

	"github.com/DmitriiTrifonov/ezh/internal/config"
	"github.com/DmitriiTrifonov/ezh/internal/edit"
	"github.com/DmitriiTrifonov/ezh/internal/ui"
)

const structureSource = `package main

type Server struct {
	Addr string
}

func (s *Server) Start() {}

func main() {}
`

// structureTestSymbols is the documentSymbol response for structureSource:
// pre-order, container names, 0-based positions, exactly as the server
// forwards them from LSP.
func structureTestSymbols(path string) []OutlineSymbol {
	return []OutlineSymbol{
		{Name: "Server", Kind: "struct", Path: path, Line: 2, Col: 5, EndLine: 4, EndCol: 1},
		{Name: "Addr", Kind: "field", Path: path, Line: 3, Col: 1, EndLine: 3, EndCol: 12, Container: "Server"},
		{Name: "Start", Kind: "method", Path: path, Line: 6, Col: 19, EndLine: 6, EndCol: 24, Container: "Server"},
		{Name: "main", Kind: "function", Path: path, Line: 8, Col: 3, EndLine: 8, EndCol: 7},
	}
}

// takeLSPRequestOf drains the LSP queues until the wanted kind arrives;
// opening a document coalesces an inlay hints refresh ahead of it.
func takeLSPRequestOf(t *testing.T, c *Core, kind LSPRequestKind) LSPRequest {
	t.Helper()
	for {
		req, ok := c.TakeLSPRequest()
		if !ok {
			t.Fatalf("no LSP request of kind %d queued", kind)
		}
		if req.Kind == kind {
			return req
		}
	}
}

// openStructureWithSymbols docks the tile, checks that the refresh went
// through the background LSP queue and feeds the symbol response.
func openStructureWithSymbols(t *testing.T, c *Core) {
	t.Helper()
	keys(c, ":tile structure<CR>")
	if !c.structureOpen() {
		t.Fatal(":tile structure did not open the tile")
	}
	if c.terminal.id != structurePanelID {
		t.Fatalf("structure tile not focused after opening: %q", c.terminal.id)
	}
	req := takeLSPRequestOf(t, c, LSPStructureSymbols)
	if req.Path != c.doc.Path || req.Version != c.doc.buf.Version() {
		t.Fatalf("structure request = %+v, want path %q version %d", req, c.doc.Path, c.doc.buf.Version())
	}
	c.ShowStructureSymbols(c.doc.Path, c.doc.buf.Version(), structureTestSymbols(c.doc.Path))
	if len(c.structure.symbols) == 0 {
		t.Fatal("structure symbols were not stored")
	}
	if len(c.structure.rows) == 0 {
		t.Fatal("structure tile has no rows after the symbol response")
	}
}

func TestStructureFlattensTreeAndJumps(t *testing.T) {
	c, _ := newCore(t, structureSource)
	openStructureWithSymbols(t, c)
	st := &c.structure
	if len(st.rows) != 4 {
		t.Fatalf("rows = %d, want 4 (Server, Addr, Start, main)", len(st.rows))
	}
	if st.rows[0].depth != 0 || !st.rows[0].container || !st.rows[0].open {
		t.Fatalf("row 0 = %+v, want an open top-level container", st.rows[0])
	}
	if st.rows[1].depth != 1 || st.rows[1].container {
		t.Fatalf("row 1 = %+v, want a nested leaf", st.rows[1])
	}
	if st.rows[3].depth != 0 {
		t.Fatalf("row 3 = %+v, want top-level main", st.rows[3])
	}
	// Enter jumps to the symbol and keeps focus on the tile.
	c.structure.selected = 2
	keys(c, "<CR>")
	if line := edit.LineOf(c.text(), head(c)); line != 6 {
		t.Fatalf("cursor line after jump = %d, want 6 (Start)", line)
	}
	if !c.structureFocused() {
		t.Fatal("jump moved focus away from the structure tile")
	}
}

func TestStructureCollapseExpandAndParent(t *testing.T) {
	c, _ := newCore(t, structureSource)
	openStructureWithSymbols(t, c)
	st := &c.structure
	st.selected = 0
	keys(c, "l") // collapse Server
	if len(st.rows) != 2 {
		t.Fatalf("rows after collapse = %d, want 2 (Server, main)", len(st.rows))
	}
	if st.rows[1].node != 3 {
		t.Fatalf("second row = %+v, want main", st.rows[1])
	}
	keys(c, "l") // expand again
	if len(st.rows) != 4 {
		t.Fatalf("rows after expand = %d, want 4", len(st.rows))
	}
	// h on a leaf moves to the parent row; h on an open container collapses.
	st.selected = 2
	keys(c, "h")
	if st.selected != 0 {
		t.Fatalf("h on a leaf selected row %d, want parent row 0", st.selected)
	}
	keys(c, "h")
	if len(st.rows) != 2 {
		t.Fatalf("rows after h on container = %d, want 2", len(st.rows))
	}
}

func TestStructureFilter(t *testing.T) {
	c, _ := newCore(t, structureSource)
	openStructureWithSymbols(t, c)
	st := &c.structure
	keys(c, "/")
	if !st.filtering {
		t.Fatal("/ did not start filtering")
	}
	keys(c, "st")
	// "st" matches Start; its ancestor Server stays visible as context.
	if len(st.rows) != 2 {
		t.Fatalf("filtered rows = %d, want 2 (Server, Start)", len(st.rows))
	}
	if st.rows[1].node != 2 {
		t.Fatalf("filtered second row = %+v, want Start", st.rows[1])
	}
	keys(c, "<BS><BS>")
	if st.filter != "" || len(st.rows) != 4 {
		t.Fatalf("rows after clearing the filter = %d (filter %q), want 4", len(st.rows), st.filter)
	}
	keys(c, "ad")
	// Addr matches; its ancestor Server stays visible as context.
	if len(st.rows) != 2 || st.rows[0].node != 0 || st.rows[1].node != 1 {
		t.Fatalf("rows for 'ad' = %+v, want Server and Addr", st.rows)
	}
	keys(c, "<Esc>")
	if st.filtering || st.filter != "" || len(st.rows) != 4 {
		t.Fatalf("Esc left filter state %+v rows=%d", st, len(st.rows))
	}
}

func TestStructureCursorTrackingAndCrumbs(t *testing.T) {
	c, _ := newCore(t, structureSource)
	c.Resize(100, 30)
	c.cfg.Breadcrumbs = true
	openStructureWithSymbols(t, c)
	st := &c.structure
	if st.active != -1 {
		t.Fatalf("active = %d at file start, want -1", st.active)
	}
	if len(st.crumbs) != 1 || st.crumbs[0].label != "main.go" || st.crumbs[0].sym != -1 {
		t.Fatalf("crumbs = %+v, want just the file segment", st.crumbs)
	}
	keys(c, "<Esc>") // leave the tile; it stays visible
	keys(c, "3j")    // line 3 is inside Addr
	if st.active != 1 {
		t.Fatalf("active = %d on line 3, want Addr (1)", st.active)
	}
	if st.selected != 1 {
		t.Fatalf("selected row = %d, want 1 (the active symbol's row)", st.selected)
	}
	if len(st.crumbs) != 3 || st.crumbs[1].label != "Server" || st.crumbs[2].label != "Addr" {
		t.Fatalf("crumbs = %+v, want main.go › Server › Addr", st.crumbs)
	}
	keys(c, "3j") // line 6 is Start
	if st.active != 2 {
		t.Fatalf("active = %d on line 6, want Start (2)", st.active)
	}
	if len(st.crumbs) != 3 || st.crumbs[2].label != "Start" || st.crumbs[2].sym != 2 {
		t.Fatalf("crumbs = %+v, want main.go › Server › Start", st.crumbs)
	}
	keys(c, "gg") // back to line 0: no symbol contains it
	if st.active != -1 || len(st.crumbs) != 1 {
		t.Fatalf("active = %d crumbs = %+v at file start, want -1 and one crumb", st.active, st.crumbs)
	}
}

func TestStructureStaleResponseDropped(t *testing.T) {
	c, _ := newCore(t, structureSource)
	openStructureWithSymbols(t, c)
	c.ShowStructureSymbols(c.doc.Path, c.doc.buf.Version()+1, nil)
	if len(c.structure.symbols) != 4 {
		t.Fatal("response with an older buffer version was applied")
	}
	c.ShowStructureSymbols("/other/file.go", c.doc.buf.Version(), structureTestSymbols("/other/file.go"))
	if len(c.structure.symbols) != 4 {
		t.Fatal("response for another file was applied")
	}
	// A cached tree for another document is dropped when tracking resumes.
	c.structure.path = "/nope.go"
	c.trackStructure()
	if len(c.structure.symbols) != 0 || len(c.structure.rows) != 0 {
		t.Fatal("trackStructure kept the symbols of another document")
	}
}

func TestStructureRenderDoesNotAllocate(t *testing.T) {
	c, _ := newCore(t, structureSource)
	c.cfg.Breadcrumbs = true
	c.cfg.ToolStrip = true
	c.Resize(80, 24)
	openStructureWithSymbols(t, c)
	keys(c, "<Esc>")
	keys(c, "6j")
	var g ui.Grid
	c.Render(&g)
	if n := testing.AllocsPerRun(50, func() { c.Render(&g) }); n != 0 {
		t.Fatalf("Render with structure tile, breadcrumbs and tool strip allocated %.2f per frame", n)
	}
}

func TestStructureLayoutPersistence(t *testing.T) {
	c, _ := newCore(t, structureSource)
	openStructureWithSymbols(t, c)
	l := c.Layout()
	found := false
	for _, name := range l.Tiles {
		if name == "structure" {
			found = true
		}
	}
	if !found {
		t.Fatalf("layout tiles = %v, want structure", l.Tiles)
	}
	if l.Sides["structure"] != "left" {
		t.Fatalf("layout side for structure = %q, want left", l.Sides["structure"])
	}
	c2, _ := newCore(t, structureSource)
	c2.ApplyLayout(l)
	if !c2.structureOpen() {
		t.Fatal("ApplyLayout did not reopen the structure tile")
	}
	if side := c2.panelSide(c2.terminals[c2.terminalIndex(structurePanelID)]); side != "left" {
		t.Fatalf("restored structure side = %q, want left", side)
	}
}

func TestStructureDefaultSideFromConfig(t *testing.T) {
	if sides := defaultTileSides(config.Tiles{}); sides[panelStructure] != "left" {
		t.Fatalf("default structure side = %q, want left", sides[panelStructure])
	}
	if sides := defaultTileSides(config.Tiles{Structure: "bottom"}); sides[panelStructure] != "bottom" {
		t.Fatalf("configured structure side = %q, want bottom", sides[panelStructure])
	}
	if sides := defaultTileSides(config.Tiles{Structure: "sideways"}); sides[panelStructure] != "left" {
		t.Fatalf("invalid structure side = %q, want the left fallback", sides[panelStructure])
	}
}

func TestStructureTileCommandMovesSide(t *testing.T) {
	c, _ := newCore(t, structureSource)
	keys(c, ":tile structure<CR>")
	keys(c, "<Esc>") // : commands run from the editor, not a focused tile
	keys(c, ":tile structure bottom<CR>")
	if side := c.panelSide(c.terminals[c.terminalIndex(structurePanelID)]); side != "bottom" {
		t.Fatalf("structure side = %q, want bottom", side)
	}
	keys(c, "<Esc>")
	keys(c, ":tile structure nonsense<CR>")
	if !strings.Contains(c.msg, "usage") {
		t.Fatalf("bad side message = %q, want the usage error", c.msg)
	}
	if side := c.panelSide(c.terminals[c.terminalIndex(structurePanelID)]); side != "bottom" {
		t.Fatalf("structure side after bad command = %q, want bottom", side)
	}
}

func TestBreadcrumbsToggleAndRefresh(t *testing.T) {
	c, _ := newCore(t, structureSource)
	if c.breadcrumbRows() != 0 {
		t.Fatal("breadcrumbs are on by default")
	}
	before := c.textRows()
	keys(c, ":set breadcrumbs<CR>")
	if !c.cfg.Breadcrumbs || c.breadcrumbRows() != 1 {
		t.Fatalf("breadcrumbs after :set = %v, rows = %d", c.cfg.Breadcrumbs, c.breadcrumbRows())
	}
	if c.textRows() != before-1 {
		t.Fatalf("text rows = %d, want %d with the breadcrumb bar", c.textRows(), before-1)
	}
	takeLSPRequestOf(t, c, LSPStructureSymbols)
	lines, _ := rows(c)
	if !strings.Contains(lines[0], "main.go") {
		t.Fatalf("breadcrumb row = %q, want the file name", lines[0])
	}
	keys(c, ":set nobreadcrumbs<CR>")
	if c.cfg.Breadcrumbs || c.breadcrumbRows() != 0 {
		t.Fatal(":set nobreadcrumbs did not hide the bar")
	}
	if len(c.structure.crumbs) != 0 {
		t.Fatalf("crumbs = %+v, want them cleared", c.structure.crumbs)
	}
	if c.textRows() != before {
		t.Fatalf("text rows = %d, want %d again", c.textRows(), before)
	}
}

func TestBreadcrumbsClickJumpsAndOpensPicker(t *testing.T) {
	c, _ := newCore(t, structureSource)
	c.Resize(100, 30)
	c.cfg.Breadcrumbs = true
	openStructureWithSymbols(t, c)
	keys(c, "<Esc>")
	keys(c, "6j") // crumbs: main.go › Server › Start
	st := &c.structure
	if len(st.crumbHits) != 3 {
		t.Fatalf("crumb hits = %d, want 3", len(st.crumbHits))
	}
	ex, _, _, _ := c.editorArea()
	// Click the Server segment: the cursor jumps to the struct.
	serverHit := st.crumbHits[1]
	c.Mouse(Mouse{X: ex + (serverHit.start+serverHit.end)/2, Y: c.tabRows(), Action: Press})
	if line := edit.LineOf(c.text(), head(c)); line != 2 {
		t.Fatalf("cursor line after crumb click = %d, want 2 (Server)", line)
	}
	// Click the file segment: the symbol picker request goes out.
	fileHit := st.crumbHits[0]
	c.Mouse(Mouse{X: ex + (fileHit.start+fileHit.end)/2, Y: c.tabRows(), Action: Press})
	takeLSPRequestOf(t, c, LSPDocumentSymbols)
}

func TestStructureTileMouseJumpAndToggle(t *testing.T) {
	c, _ := newCore(t, structureSource)
	openStructureWithSymbols(t, c)
	keys(c, "<Esc>")
	tx, ty, tw, _ := c.terminalRect(c.terminalIndex(structurePanelID))
	// Click the Start row (index 2): jumps, focus stays on the tile.
	c.Mouse(Mouse{X: tx + tw - 2, Y: ty + 2, Action: Press})
	if line := edit.LineOf(c.text(), head(c)); line != 6 {
		t.Fatalf("cursor line after row click = %d, want 6 (Start)", line)
	}
	// Click the Server marker column: collapses the container.
	c.Mouse(Mouse{X: tx + 1, Y: ty, Action: Press})
	if len(c.structure.rows) != 2 {
		t.Fatalf("rows after marker click = %d, want 2 (collapsed)", len(c.structure.rows))
	}
	if !c.structureFocused() {
		t.Fatal("tile click did not focus the tile")
	}
}

func TestStructureFilterSpaceUnicodeAndStatus(t *testing.T) {
	c, _ := newCore(t, structureSource)
	openStructureWithSymbols(t, c)

	keys(c, "/a бв")
	if c.tileLeader {
		t.Fatal("Space during structure filter triggered tileLeader")
	}
	if got := c.structure.filter; got != "a бв" {
		t.Fatalf("filter = %q, want %q", got, "a бв")
	}
	if got := c.structureStatusLine(); got != " FILTER /a бв " {
		t.Fatalf("status while filtering = %q, want %q", got, " FILTER /a бв ")
	}
	keys(c, "<BS><CR>")
	if got := c.structure.filter; got != "a б" {
		t.Fatalf("filter after UTF-8 backspace = %q, want %q", got, "a б")
	}
	if got := c.structureStatusLine(); got != " STRUCTURE /a б " {
		t.Fatalf("status after confirm = %q, want %q", got, " STRUCTURE /a б ")
	}
	keys(c, "/<Esc>")
	if got := c.structureStatusLine(); got != " STRUCTURE " {
		t.Fatalf("status after clear = %q, want %q", got, " STRUCTURE ")
	}
}
