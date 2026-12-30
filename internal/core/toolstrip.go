package core

import (
	"strings"

	"github.com/DmitriiTrifonov/ezh/internal/ui"
)

const (
	// toolStripWidthCells is the narrow stripe: indicator, icon and divider.
	// Shortcut digits are not permanent (task 20); they appear only while
	// the Space tile leader is active.
	toolStripWidthCells = 3
	toolStripIndicatorX = 0
	toolStripIconX      = 1
	toolStripCount      = 8
)

// toolStripAction identifies a right-click menu entry for one strip item.
const (
	toolStripActionToggle = iota + 1
	toolStripActionDockLeft
	toolStripActionDockRight
	toolStripActionDockBottom
	toolStripActionDockTop
)

type toolStripItem struct {
	name   string
	icon   rune
	kind   panelKind
	id     string
	hotkey rune // Space digit that toggles this tile, 0 when unmapped
}

// toolStripItems uses non-emoji BMP runes. The project sandwich is the sole
// East Asian Ambiguous exception; ezh measures it as one cell.
var toolStripItems = [toolStripCount]toolStripItem{
	{name: "project", icon: '≡', kind: panelProject, id: projectPanelID, hotkey: '1'},
	{name: "structure", icon: '≣', kind: panelStructure, id: structurePanelID, hotkey: '2'},
	{name: "commit", icon: '✔', kind: panelCommit, id: commitPanelID, hotkey: '5'},
	{name: "git", icon: '⇅', kind: panelGit, id: gitPanelID, hotkey: '4'},
	{name: "problems", icon: '⊗', kind: panelProblems, id: problemsPanelID, hotkey: '3'},
	{name: "debug", icon: '►', kind: panelDebug, id: debugPanelID, hotkey: '6'},
	{name: "agent", icon: '✦', kind: panelChat, hotkey: '9'},
	{name: "db", icon: '⌸', kind: panelDB, id: dbPanelID, hotkey: '8'},
}

func (c *Core) toolStripWidth() int {
	if !c.cfg.ToolStrip || c.w < 16 {
		return 0
	}
	return toolStripWidthCells
}

func (c *Core) toolStripRows() [toolStripCount]int {
	var rows [toolStripCount]int
	switch {
	case c.h >= 17:
		rows = [toolStripCount]int{1, 3, 5, 7, 9, 11, 13, 15}
	case c.h >= 12:
		rows = [toolStripCount]int{0, 1, 3, 5, 7, 8, 10, 11}
	case c.h >= 8:
		rows = [toolStripCount]int{0, 1, 2, 3, 4, 5, 6, 7}
	default:
		rows = [toolStripCount]int{0, 1, 2, 3, 4, 5, 6, 7}
	}
	for i, y := range rows {
		if y >= c.h {
			rows[i] = -1
		}
	}
	return rows
}

// renderToolStrip draws the IDEA-style vertical icon stripe along the left
// edge. It runs on the render path and must not allocate.
func (c *Core) renderToolStrip(g *ui.Grid) {
	w := c.toolStripWidth()
	if w == 0 {
		return
	}
	g.Fill(0, 0, w, c.h, ' ', c.theme.Status)
	for sy := 0; sy < c.h; sy++ {
		g.Set(w-1, sy, '│', c.theme.StatusDim)
	}
	accent := ui.Style{Fg: c.theme.ModeNormal.Bg, Bg: c.theme.Status.Bg, Attr: ui.Bold}
	c.toolStripY = c.toolStripRows()
	for i, item := range toolStripItems {
		y := c.toolStripY[i]
		if y < 0 {
			continue
		}
		open, focused := c.toolStripItemState(item)
		switch {
		case focused:
			g.Set(toolStripIndicatorX, y, '▎', accent)
			g.Set(toolStripIconX, y, item.icon, accent)
		case open:
			g.Set(toolStripIndicatorX, y, '▎', c.theme.StatusDim)
			g.Set(toolStripIconX, y, item.icon, c.theme.Status)
		case c.toolStripItemCollapsed(item):
			g.Set(toolStripIndicatorX, y, '·', c.theme.StatusDim)
			g.Set(toolStripIconX, y, item.icon, c.theme.StatusDim)
		default:
			g.Set(toolStripIconX, y, item.icon, c.theme.StatusDim)
		}
		// Which-key style hints: the Space <n> digit replaces the divider
		// only while the tile leader is active (task 20).
		if c.tileLeader && item.hotkey != 0 {
			g.Set(toolStripIconX+1, y, item.hotkey, c.theme.Status)
		}
	}
}

// toolStripItemIndex returns the index of the strip item with the name.
func toolStripItemIndex(name string) int {
	for i, item := range toolStripItems {
		if item.name == name {
			return i
		}
	}
	return -1
}

// toolStripTileLabel capitalizes an item name for the context menu title.
func toolStripTileLabel(name string) string {
	if name == "db" {
		return "DB"
	}
	if name == "" {
		return name
	}
	return strings.ToUpper(name[:1]) + name[1:]
}

// openToolStripContext opens the right-click menu for one non-agent strip
// item: its label and hotkey, a state-aware toggle and the dock-side
// actions. It reuses the palette mechanism instead of new popup state.
func (c *Core) openToolStripContext(item toolStripItem, x, y int) {
	label := toolStripTileLabel(item.name)
	title := " " + label + " "
	if item.hotkey != 0 {
		title = " " + label + " (Space " + string(item.hotkey) + ") "
	}
	width := min(max(len(title)+2, 26), 44)
	c.palette = paletteState{kind: paletteToolStrip, title: title, x: x, y: y, width: width}
	open, focused := c.toolStripItemState(item)
	toggle := "Open"
	switch {
	case open && focused:
		toggle = "Hide"
	case open:
		toggle = "Focus"
	}
	c.palette.all = append(c.palette.all, paletteItem{label: toggle, command: item.name, action: toolStripActionToggle})
	c.palette.all = append(c.palette.all,
		paletteItem{label: "Dock Left", command: item.name, action: toolStripActionDockLeft},
		paletteItem{label: "Dock Right", command: item.name, action: toolStripActionDockRight},
		paletteItem{label: "Dock Bottom", command: item.name, action: toolStripActionDockBottom},
		paletteItem{label: "Dock Top", command: item.name, action: toolStripActionDockTop},
	)
	c.palette.items = append(c.palette.items, c.palette.all...)
}

// toolStripContextAction applies one right-click menu entry.
func (c *Core) toolStripContextAction(item paletteItem) {
	index := toolStripItemIndex(item.command)
	if index < 0 {
		return
	}
	tool := toolStripItems[index]
	switch item.action {
	case toolStripActionToggle:
		open, focused := c.toolStripItemState(tool)
		switch {
		case !open:
			c.openToolStripTile(tool)
		case focused:
			c.collapseTerminal(tool.id)
		default:
			c.FocusTerminal(tool.id)
		}
	case toolStripActionDockLeft, toolStripActionDockRight, toolStripActionDockBottom, toolStripActionDockTop:
		side := ""
		switch item.action {
		case toolStripActionDockLeft:
			side = "left"
		case toolStripActionDockRight:
			side = "right"
		case toolStripActionDockBottom:
			side = "bottom"
		case toolStripActionDockTop:
			side = "top"
		}
		if err := c.setPanelKindSide(tool.kind, side); err != nil {
			c.fail(err.Error())
			return
		}
		if open, _ := c.toolStripItemState(tool); open {
			c.FocusTerminal(tool.id)
		} else {
			c.openToolStripTile(tool)
		}
	}
}

// openToolStripTile opens and focuses one component tile, mirroring the
// open branches of toggleToolStripItem.
func (c *Core) openToolStripTile(item toolStripItem) {
	switch item.name {
	case "project":
		c.showProjectPanel()
	case "structure":
		c.showStructurePanel()
	case "commit":
		c.openCommit("")
	case "git":
		c.openGitLog("")
	case "problems":
		c.openProblems()
	case "debug":
		c.showDebugPanel(true)
	case "db":
		c.dbOpenTile()
	}
}

func (c *Core) toolStripItemState(item toolStripItem) (open, focused bool) {
	if item.id != "" {
		for _, p := range c.terminals {
			if p.id == item.id {
				return true, c.terminal.id == p.id
			}
		}
		return false, false
	}
	for _, p := range c.terminals {
		if p.kind == panelChat || p.kind == panelTerminal {
			open = true
			if c.terminal.id == p.id {
				focused = true
			}
		}
	}
	return open, focused
}

func (c *Core) toolStripItemCollapsed(item toolStripItem) bool {
	if item.id != "" {
		for _, p := range c.collapsed {
			if p.id == item.id {
				return true
			}
		}
		return false
	}
	for _, p := range c.collapsed {
		if !isComponentPanelID(p.id) {
			return true
		}
	}
	return false
}

func isComponentPanelID(id string) bool {
	switch id {
	case projectPanelID, structurePanelID, debugPanelID, gitPanelID, problemsPanelID, commitPanelID, testPanelID, dbPanelID:
		return true
	}
	return false
}

func (c *Core) toolStripMouse(m Mouse) bool {
	w := c.toolStripWidth()
	if w == 0 || c.fullTerminalIndex() >= 0 || m.X < 0 || m.X >= w {
		return false
	}
	if m.Action != Press && m.Action != Context {
		return true
	}
	rows := c.toolStripRows()
	for i, y := range rows {
		if y == m.Y {
			item := toolStripItems[i]
			switch m.Action {
			case Press:
				c.toggleToolStripItem(item)
			case Context:
				if item.name == "agent" {
					c.openAgentMenu(m.X, m.Y, "")
				} else {
					c.openToolStripContext(item, m.X, m.Y)
				}
			}
			return true
		}
	}
	return true
}

func (c *Core) toggleToolStripItem(item toolStripItem) {
	switch item.name {
	case "project":
		if c.projectOpen() {
			c.collapseTerminal(projectPanelID)
		} else {
			c.openToolStripTile(item)
		}
	case "structure":
		if c.structureOpen() {
			c.collapseTerminal(structurePanelID)
		} else {
			c.openToolStripTile(item)
		}
	case "commit":
		if c.commitOpen() {
			c.collapseTerminal(commitPanelID)
		} else {
			c.openToolStripTile(item)
		}
	case "git":
		if c.gitOpen() {
			c.collapseTerminal(gitPanelID)
		} else {
			c.openToolStripTile(item)
		}
	case "problems":
		if c.problemsOpen() {
			c.collapseTerminal(problemsPanelID)
		} else {
			c.openToolStripTile(item)
		}
	case "debug":
		if c.debugOpen() {
			c.collapseTerminal(debugPanelID)
		} else {
			c.openToolStripTile(item)
		}
	case "db":
		if c.dbOpen() {
			c.collapseTerminal(dbPanelID)
		} else {
			c.openToolStripTile(item)
		}
	case "agent":
		if c.chat.id != "" {
			if c.terminalIndex(c.chat.id) >= 0 {
				c.collapseTerminal(c.chat.id)
				return
			}
			if !c.chat.closed {
				c.agentReq = &AgentRequest{Action: AgentShow, ID: c.chat.id}
				return
			}
		}
		for _, p := range c.terminals {
			if p.kind == panelTerminal {
				if c.terminal.id == p.id {
					c.collapseTerminal(p.id)
				} else {
					c.FocusTerminal(p.id)
				}
				return
			}
		}
		for _, p := range c.collapsed {
			if !isComponentPanelID(p.id) {
				c.reopenCollapsed(p.id)
				return
			}
		}
		c.agentReq = &AgentRequest{Action: AgentRun}
	}
}
