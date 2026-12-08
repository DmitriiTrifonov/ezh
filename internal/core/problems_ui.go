package core

import (
	"github.com/DmitriiTrifonov/ezh/internal/ui"
)

// problemsPanelID is the tile id of the problems tool window.
const problemsPanelID = "problems"

type problemsState struct {
	items    []paletteItem
	selected int
	top      int
}

// problemsOpen reports whether the diagnostics list is docked as a tile.
func (c *Core) problemsOpen() bool { return c.terminalIndex(problemsPanelID) >= 0 }

// problemsFocused reports whether the problems tile has keyboard focus.
func (c *Core) problemsFocused() bool { return c.terminal.id == problemsPanelID }

// problemsRows is the number of rows visible in the problems tile.
func (c *Core) problemsRows() int {
	if index := c.terminalIndex(problemsPanelID); index >= 0 {
		_, _, _, h := c.terminalRect(index)
		return max(h-1, 1)
	}
	return max(c.h-3, 1)
}

// showProblemsPanel docks the diagnostics list as a tile and focuses it.
func (c *Core) showProblemsPanel() {
	c.showPanel(terminalState{id: problemsPanelID, title: "Problems", kind: panelProblems, status: " PROBLEMS "})
}

// problemsKey handles keys while the problems tile is focused.
func (c *Core) problemsKey(key string) {
	switch key {
	case "<Esc>", "<F10>":
		c.FocusEditor()
	case "j", "<Down>":
		c.problemsMove(1)
	case "k", "<Up>":
		c.problemsMove(-1)
	case "<PgDn>":
		c.problemsMove(c.problemsRows())
	case "<PgUp>":
		c.problemsMove(-c.problemsRows())
	case "<CR>", "l":
		c.problemsActivate()
	case "q":
		c.collapseTerminal(problemsPanelID)
	}
}

func (c *Core) problemsMove(delta int) {
	if len(c.problems.items) == 0 {
		return
	}
	c.problems.selected = min(max(c.problems.selected+delta, 0), len(c.problems.items)-1)
	rows := c.problemsRows()
	if c.problems.selected < c.problems.top {
		c.problems.top = c.problems.selected
	}
	if c.problems.selected >= c.problems.top+rows {
		c.problems.top = c.problems.selected - rows + 1
	}
}

func (c *Core) problemsActivate() {
	if c.problems.selected < 0 || c.problems.selected >= len(c.problems.items) {
		return
	}
	item := c.problems.items[c.problems.selected]
	if item.path == "" {
		return
	}
	if err := c.RevealPath(item.path, item.line, max(item.col, 1)); err != nil {
		c.fail(err.Error())
		return
	}
	c.FocusEditor()
}

// problemsTileMouse handles clicks and the wheel inside the problems tile.
func (c *Core) problemsTileMouse(panel *terminalState, x, y, w, h int, m Mouse) {
	if m.Action == Press || m.Action == Context {
		c.FocusTerminal(panel.id)
	}
	switch m.Action {
	case WheelUp:
		c.problems.top = max(c.problems.top-wheelStep, 0)
	case WheelDown:
		c.problems.top = min(c.problems.top+wheelStep, max(len(c.problems.items)-1, 0))
	case Press:
		row := m.Y - y
		index := c.problems.top + row
		if row >= 0 && row < max(h-1, 0) && index >= 0 && index < len(c.problems.items) {
			c.problems.selected = index
			c.problemsActivate()
		}
	}
}

// renderProblemsTile draws the diagnostics list inside the tile content rect.
func (c *Core) renderProblemsTile(g *ui.Grid, x, y, w, h int, focused bool) {
	if len(c.problems.items) == 0 {
		g.Text(x+1, y, x+w, "No problems detected", c.theme.StatusDim)
		return
	}
	for row := 0; row < h; row++ {
		index := c.problems.top + row
		if index >= len(c.problems.items) {
			break
		}
		item := &c.problems.items[index]
		st := c.theme.Text
		if index == c.problems.selected {
			st = c.theme.Selection
			if focused {
				st.Attr |= ui.Reverse
			}
		}
		g.Fill(x, y+row, w, 1, ' ', st)
		g.Text(x+1, y+row, x+w, item.label, st)
	}
}
