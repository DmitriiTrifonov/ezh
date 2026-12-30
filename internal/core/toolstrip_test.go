package core

import (
	"strings"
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

	// The strip is three cells: indicator, icon and divider. Shortcut
	// digits are not permanent (task 20), so the divider column stays '│'.
	projY := c.toolStripY[0]
	bar := g.At(toolStripIndicatorX, projY)
	icon := g.At(toolStripIconX, projY)
	border := g.At(toolStripWidthCells-1, projY)
	if bar.Ch != '▎' || icon.Ch != toolStripItems[0].icon || border.Ch != '│' {
		t.Fatalf("focused tool strip cells = %q %q %q, want '▎' %q '│'", bar.Ch, icon.Ch, border.Ch, toolStripItems[0].icon)
	}
	if bar.Style.Bg != c.theme.Status.Bg || icon.Style.Bg != c.theme.Status.Bg || border.Style.Bg != c.theme.Status.Bg {
		t.Fatalf("focused tool strip bg = (%v, %v, %v), want strip bg %v", bar.Style.Bg, icon.Style.Bg, border.Style.Bg, c.theme.Status.Bg)
	}
	if bar.Style.Fg != c.theme.ModeNormal.Bg || icon.Style.Fg != c.theme.ModeNormal.Bg {
		t.Fatalf("focused tool strip fg = (%v, %v), want accent %v", bar.Style.Fg, icon.Style.Fg, c.theme.ModeNormal.Bg)
	}

	// Collapsing moves the dot indicator to the left edge as well.
	c.collapseTerminal(projectPanelID)
	c.Render(&g)
	dot := g.At(toolStripIndicatorX, projY)
	icon = g.At(toolStripIconX, projY)
	border = g.At(toolStripWidthCells-1, projY)
	if dot.Ch != '·' || icon.Ch != toolStripItems[0].icon || border.Ch != '│' {
		t.Fatalf("collapsed tool strip cells = %q %q %q, want '·' %q '│'", dot.Ch, icon.Ch, border.Ch, toolStripItems[0].icon)
	}
}

// TestToolStripLeaderHints checks that the Space <n> digits appear only
// while the tile leader is active and disappear when it completes or
// cancels (task 20).
func TestToolStripLeaderHints(t *testing.T) {
	c, _ := newCore(t, "package main\n")
	c.cfg.ToolStrip = true
	c.Resize(80, 20)

	// Idle: no shortcut digit next to any icon, only the divider.
	var g ui.Grid
	c.Render(&g)
	for i, item := range toolStripItems {
		if item.hotkey == 0 {
			continue
		}
		if y := c.toolStripY[i]; y >= 0 && g.At(toolStripIconX+1, y).Ch != '│' {
			t.Fatalf("idle %s row shows %q next to the icon, want divider '│'", item.name, g.At(toolStripIconX+1, y).Ch)
		}
	}

	// Open and focus the project tile so Space arms the tile leader.
	keys(c, " 1")
	if c.terminal.id != projectPanelID {
		t.Fatalf("Space 1 focused %q, want the project tile", c.terminal.id)
	}
	keys(c, " ")
	if !c.tileLeader {
		t.Fatal("Space in the focused project tile did not arm the tile leader")
	}

	// While the leader is active every icon shows its digit in place of
	// the divider.
	c.Render(&g)
	for i, item := range toolStripItems {
		if item.hotkey == 0 {
			continue
		}
		if y := c.toolStripY[i]; y >= 0 && g.At(toolStripIconX+1, y).Ch != item.hotkey {
			t.Fatalf("leader hint for %s = %q, want %q", item.name, g.At(toolStripIconX+1, y).Ch, item.hotkey)
		}
	}

	// Any other key cancels the leader and the digits disappear.
	keys(c, "<Esc>")
	if c.tileLeader {
		t.Fatal("Esc did not cancel the tile leader")
	}
	c.Render(&g)
	if y := c.toolStripY[0]; g.At(toolStripIconX+1, y).Ch != '│' {
		t.Fatalf("cancelled leader still shows %q, want divider '│'", g.At(toolStripIconX+1, y).Ch)
	}

	// A digit completes the leader, toggles the tile and clears the hints.
	// Esc returned focus to the editor, so focus the tile again first.
	c.FocusTerminal(projectPanelID)
	keys(c, " ")
	if !c.tileLeader {
		t.Fatal("second Space did not arm the tile leader")
	}
	keys(c, "1")
	if c.tileLeader {
		t.Fatal("digit did not complete the tile leader")
	}
	if c.terminalIndex(projectPanelID) >= 0 {
		t.Fatal("Space 1 from the focused project tile did not hide it")
	}
	c.Render(&g)
	for i, item := range toolStripItems {
		if item.hotkey == 0 {
			continue
		}
		if y := c.toolStripY[i]; y >= 0 && g.At(toolStripIconX+1, y).Ch != '│' {
			t.Fatalf("after the leader %s row shows %q, want divider '│'", item.name, g.At(toolStripIconX+1, y).Ch)
		}
	}
}

// TestToolStripContextMenu checks the right-click menu on tool-strip icons
// (task 20): the item name with its hotkey, a state-aware toggle and the
// dock-side actions. The agent icon keeps the agent menu (agent_tabs_test).
func TestToolStripContextMenu(t *testing.T) {
	c, _ := newCore(t, "package main\n")
	c.cfg.ToolStrip = true
	c.Resize(80, 20)
	var g ui.Grid
	c.Render(&g)

	menuItem := func(action int) int {
		for i, item := range c.palette.items {
			if item.action == action {
				return i
			}
		}
		t.Fatalf("menu item %d missing from %+v", action, c.palette.items)
		return -1
	}
	activate := func(action int) {
		c.palette.selected = menuItem(action)
		c.paletteActivate()
	}

	// Right-click the hidden project icon: menu shows the name and hotkey,
	// the toggle offers Open, and activating it opens and focuses the tile.
	projY := c.toolStripY[0]
	c.Mouse(Mouse{X: toolStripIconX, Y: projY, Action: Context})
	if c.palette.kind != paletteToolStrip {
		t.Fatalf("project icon right-click opened palette kind %v", c.palette.kind)
	}
	if !strings.Contains(c.palette.title, "Project") || !strings.Contains(c.palette.title, "Space 1") {
		t.Fatalf("menu title = %q, want it to contain Project and Space 1", c.palette.title)
	}
	if label := c.palette.items[menuItem(toolStripActionToggle)].label; label != "Open" {
		t.Fatalf("hidden tile toggle = %q, want Open", label)
	}
	for _, action := range []int{toolStripActionDockLeft, toolStripActionDockRight, toolStripActionDockBottom, toolStripActionDockTop} {
		if menuItem(action) < 0 {
			t.Fatalf("menu is missing dock action %d", action)
		}
	}
	activate(toolStripActionToggle)
	if c.palette.kind != 0 {
		t.Fatal("activating a menu item did not close the menu")
	}
	if !c.projectOpen() || c.terminal.id != projectPanelID {
		t.Fatalf("menu Open: project open=%v focused=%q", c.projectOpen(), c.terminal.id)
	}

	// Right-click the focused tile: the toggle now offers Hide.
	c.Render(&g)
	c.Mouse(Mouse{X: toolStripIconX, Y: projY, Action: Context})
	if label := c.palette.items[menuItem(toolStripActionToggle)].label; label != "Hide" {
		t.Fatalf("focused tile toggle = %q, want Hide", label)
	}
	activate(toolStripActionToggle)
	if c.terminalIndex(projectPanelID) >= 0 {
		t.Fatal("menu Hide did not collapse the project tile")
	}

	// Dock actions move an open tile and open a hidden one on the side.
	structY := c.toolStripY[toolStripRowOf("structure")]
	c.Mouse(Mouse{X: toolStripIconX, Y: structY, Action: Context})
	activate(toolStripActionDockRight)
	index := c.terminalIndex(structurePanelID)
	if index < 0 {
		t.Fatal("menu Dock Right did not open the structure tile")
	}
	if side := c.panelSide(c.terminals[index]); side != "right" {
		t.Fatalf("structure side after Dock Right = %q, want right", side)
	}

	// The visible but unfocused tile offers Focus.
	c.collapseTerminal(structurePanelID)
	c.showStructurePanel()
	c.FocusEditor()
	c.Render(&g)
	c.Mouse(Mouse{X: toolStripIconX, Y: structY, Action: Context})
	if label := c.palette.items[menuItem(toolStripActionToggle)].label; label != "Focus" {
		t.Fatalf("unfocused visible tile toggle = %q, want Focus", label)
	}
	activate(toolStripActionToggle)
	if c.terminal.id != structurePanelID {
		t.Fatalf("menu Focus left focus on %q", c.terminal.id)
	}
}

// TestToolStripContextMenuDBLabel checks the capitalized DB label and the
// Space 8 hotkey in the db icon menu title.
func TestToolStripContextMenuDBLabel(t *testing.T) {
	c, _ := newCore(t, "package main\n")
	c.cfg.ToolStrip = true
	c.Resize(80, 20)
	c.Mouse(Mouse{X: toolStripIconX, Y: c.toolStripRows()[toolStripRowOf("db")], Action: Context})
	if c.palette.kind != paletteToolStrip {
		t.Fatalf("db icon right-click opened palette kind %v", c.palette.kind)
	}
	if !strings.Contains(c.palette.title, "DB (Space 8)") {
		t.Fatalf("db menu title = %q, want it to contain DB (Space 8)", c.palette.title)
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
