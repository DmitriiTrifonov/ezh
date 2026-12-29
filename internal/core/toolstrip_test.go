package core

import (
	"testing"

	"github.com/mattn/go-runewidth"

	"github.com/DmitriiTrifonov/ezh/internal/config"
	"github.com/DmitriiTrifonov/ezh/internal/ui"
)

// toolStripRowOf returns the tool strip index of the item with the name.
func toolStripRowOf(name string) int {
	for i, item := range toolStripItems {
		if item.name == name {
			return i
		}
	}
	return -1
}

func TestMultiSideIDEADefaults(t *testing.T) {
	c, _ := newCore(t, "package main\n\nfunc main() {}\n")
	c.Resize(100, 30)

	c.showProjectPanel()
	c.openProblems()
	c.ShowTerminal("agent-1", "kimi", markedTerminalFrame('A'))

	pi := c.terminalIndex(projectPanelID)
	pr := c.terminalIndex(problemsPanelID)
	ai := c.terminalIndex("agent-1")
	if pi < 0 || pr < 0 || ai < 0 {
		t.Fatalf("missing tiles: project=%d problems=%d agent=%d", pi, pr, ai)
	}

	px, py, pw, ph := c.terminalRect(pi)
	bx, by, bw, bh := c.terminalRect(pr)
	ax, ay, aw, ah := c.terminalRect(ai)
	ex, ey, ew, eh := c.editorArea()

	// Project is on the left, full height.
	if px != 0 || py != 0 || ph != 30 {
		t.Fatalf("project rect = (%d,%d,%d,%d), want left full height", px, py, pw, ph)
	}
	// Agent is on the right, full height.
	if ax+aw != 100 || ay != 0 || ah != 30 {
		t.Fatalf("agent rect = (%d,%d,%d,%d), want right full height", ax, ay, aw, ah)
	}
	// Editor sits between left and right, above bottom.
	if ex != pw+1 || ey != 0 || ex+ew+1 != ax {
		t.Fatalf("editor rect = (%d,%d,%d,%d) between left=%d and right=%d", ex, ey, ew, eh, pw, ax)
	}
	// Problems is at the bottom, spanning the middle column below the editor.
	if bx != ex || bw != ew || by != eh+1 || by+bh != 30 {
		t.Fatalf("problems rect = (%d,%d,%d,%d), editor=(%d,%d,%d,%d)", bx, by, bw, bh, ex, ey, ew, eh)
	}
}

func TestToolStripClickTogglesTiles(t *testing.T) {
	c, _ := newCore(t, "package main\n")
	c.cfg.ToolStrip = true
	c.Resize(80, 20)

	var g ui.Grid
	c.Render(&g)

	// Editor starts after the 4-column tool strip.
	ex, _, ew, _ := c.editorArea()
	if ex != toolStripWidthCells || ew != 80-toolStripWidthCells {
		t.Fatalf("editor area with tool strip = x:%d w:%d, want x:%d w:%d", ex, ew, toolStripWidthCells, 80-toolStripWidthCells)
	}
	if cell := g.At(toolStripWidthCells-1, 0); cell.Ch != '│' {
		t.Fatalf("tool strip right border = %q, want '│'", cell.Ch)
	}
	for i, item := range toolStripItems {
		if cell := g.At(toolStripIconX, c.toolStripY[i]); cell.Ch != item.icon {
			t.Fatalf("%s icon = %q, want %q at x=%d", item.name, cell.Ch, item.icon, toolStripIconX)
		}
	}

	// Clicking the Project icon opens Project on the left, clicking again collapses it.
	projY := c.toolStripY[0]
	if projY < 0 {
		t.Fatal("project icon row not rendered")
	}
	c.Mouse(Mouse{X: 1, Y: projY, Action: Press})
	if !c.projectOpen() {
		t.Fatal("clicking project icon did not open project tile")
	}
	px, _, _, _ := c.terminalRect(c.terminalIndex(projectPanelID))
	if px != toolStripWidthCells {
		t.Fatalf("left-docked project starts at x=%d, want %d (after tool strip)", px, toolStripWidthCells)
	}
	c.Mouse(Mouse{X: 1, Y: projY, Action: Press})
	if c.projectOpen() {
		t.Fatal("second click on project icon did not collapse project tile")
	}

	// Clicking the Structure icon opens the outline tile at the left.
	structY := c.toolStripY[toolStripRowOf("structure")]
	if structY < 0 {
		t.Fatal("structure icon row not rendered")
	}
	c.Mouse(Mouse{X: 1, Y: structY, Action: Press})
	if !c.structureOpen() {
		t.Fatal("clicking structure icon did not open structure tile")
	}
	if side := c.panelSide(c.terminals[c.terminalIndex(structurePanelID)]); side != "left" {
		t.Fatalf("structure side = %q, want left", side)
	}
	c.Mouse(Mouse{X: 1, Y: structY, Action: Press})
	if c.structureOpen() {
		t.Fatal("second click on structure icon did not collapse structure tile")
	}

	// Clicking the Problems icon opens Problems at the bottom.
	probY := c.toolStripY[toolStripRowOf("problems")]
	c.Mouse(Mouse{X: 1, Y: probY, Action: Press})
	if !c.problemsOpen() {
		t.Fatal("clicking problems icon did not open problems tile")
	}
	if c.panelSide(c.terminals[c.terminalIndex(problemsPanelID)]) != "bottom" {
		t.Fatalf("problems side = %q, want bottom", c.panelSide(c.terminals[c.terminalIndex(problemsPanelID)]))
	}

	// Clicking the Agent icon with no running agents queues AgentRun.
	agentY := c.toolStripY[toolStripRowOf("agent")]
	c.Mouse(Mouse{X: 1, Y: agentY, Action: Press})
	req, ok := c.TakeAgentRequest()
	if !ok || req.Action != AgentRun {
		t.Fatalf("clicking agent icon = %+v, ok=%v, want AgentRun", req, ok)
	}

	// :set notoolstrip hides the strip and returns full width to the editor.
	c.FocusEditor()
	keys(c, ":set notoolstrip<CR>")
	if c.toolStripWidth() != 0 {
		t.Fatal(":set notoolstrip did not hide the tool strip")
	}
}

func TestToolStripRenderDoesNotAllocate(t *testing.T) {
	c, _ := newCore(t, "package main\n\nfunc main() {}\n")
	c.cfg.ToolStrip = true
	c.Resize(80, 20)
	c.showProjectPanel()
	c.openProblems()
	var g ui.Grid
	c.Render(&g)
	if n := testing.AllocsPerRun(50, func() { c.Render(&g) }); n != 0 {
		t.Fatalf("Render with tool strip and multi-side tiles allocated %.2f times per frame", n)
	}
}

func TestToolStripIconsSingleWidthAndFocusedStyle(t *testing.T) {
	ambiguous := runewidth.NewCondition()
	ambiguous.EastAsianWidth = true
	for _, item := range toolStripItems {
		if w := runewidth.RuneWidth(item.icon); w != 1 {
			t.Errorf("icon %q (%U) for %s has width %d, want 1", item.icon, item.icon, item.name, w)
		}
		if item.icon != '≡' {
			if w := ambiguous.RuneWidth(item.icon); w != 1 {
				t.Errorf("icon %q (%U) for %s is East-Asian ambiguous (width %d)", item.icon, item.icon, item.name, w)
			}
		}
	}

	c, _ := newCore(t, "package main\n")
	c.cfg.ToolStrip = true
	c.Resize(80, 20)
	c.showProjectPanel()
	var g ui.Grid
	c.Render(&g)

	projY := c.toolStripY[0]
	bar := g.At(toolStripIndicatorX, projY)
	icon := g.At(toolStripIconX, projY)
	rightPad := g.At(2, projY)
	border := g.At(3, projY)
	if bar.Ch != '▎' || icon.Ch != toolStripItems[0].icon || rightPad.Ch != toolStripItems[0].hotkey || border.Ch != '│' {
		t.Fatalf("focused tool strip cells = %q %q %q %q, want '▎' %q %q '│'", bar.Ch, icon.Ch, rightPad.Ch, border.Ch, toolStripItems[0].icon, toolStripItems[0].hotkey)
	}
	if bar.Style.Bg != c.theme.Status.Bg || icon.Style.Bg != c.theme.Status.Bg || rightPad.Style.Bg != c.theme.Status.Bg {
		t.Fatalf("focused tool strip bg = (%v, %v, %v), want strip bg %v", bar.Style.Bg, icon.Style.Bg, rightPad.Style.Bg, c.theme.Status.Bg)
	}
	if bar.Style.Fg != c.theme.ModeNormal.Bg || icon.Style.Fg != c.theme.ModeNormal.Bg {
		t.Fatalf("focused tool strip fg = (%v, %v), want accent %v", bar.Style.Fg, icon.Style.Fg, c.theme.ModeNormal.Bg)
	}

	// Collapsing moves the dot indicator to the left edge as well.
	c.collapseTerminal(projectPanelID)
	c.Render(&g)
	dot := g.At(toolStripIndicatorX, projY)
	icon = g.At(toolStripIconX, projY)
	rightPad = g.At(2, projY)
	if dot.Ch != '·' || icon.Ch != toolStripItems[0].icon || rightPad.Ch != toolStripItems[0].hotkey {
		t.Fatalf("collapsed tool strip cells = %q %q %q, want '·' %q %q", dot.Ch, icon.Ch, rightPad.Ch, toolStripItems[0].icon, toolStripItems[0].hotkey)
	}
}

func TestConfigTileSidesOverride(t *testing.T) {
	cfg := config.Default().Editor
	cfg.Tiles.Project = "right"
	cfg.Tiles.Problems = "top"
	c, err := New(cfg, "")
	if err != nil {
		t.Fatal(err)
	}
	if c.tileSides[panelProject] != "right" || c.tileSides[panelProblems] != "top" {
		t.Fatalf("tile sides = %+v", c.tileSides)
	}
}
