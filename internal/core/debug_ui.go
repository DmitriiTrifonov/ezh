package core

import (
	"github.com/DmitriiTrifonov/ezh/internal/ui"
)

// debugPanelID is the tile id of the debugger tool window.
const debugPanelID = "debug"

// debugOpen reports whether the debugger is docked as a tile.
func (c *Core) debugOpen() bool { return c.terminalIndex(debugPanelID) >= 0 }

// debugFocused reports whether the debug tile has keyboard focus.
func (c *Core) debugFocused() bool { return c.terminal.id == debugPanelID }

// debugStatusLine is the tile's status-bar title for the current state.
func (c *Core) debugStatusLine() string {
	switch c.debug.state {
	case DebugStarting:
		return " DEBUG · starting "
	case DebugRunning:
		return " DEBUG · running "
	case DebugPaused:
		return " DEBUG · paused "
	case DebugTerminated:
		return " DEBUG · stopped "
	}
	return " DEBUG "
}

// debugRows is the number of rows visible in the debug tile.
func (c *Core) debugRows() int {
	if index := c.terminalIndex(debugPanelID); index >= 0 {
		_, _, _, h := c.terminalRect(index)
		return max(h-1, 1)
	}
	return max(c.textRows()-3, 1)
}

// showDebugPanel docks the debugger as a tile. When focus is false the editor
// keeps keyboard focus, which is what starting or hitting a breakpoint does.
func (c *Core) showDebugPanel(focus bool) {
	c.showPanel(terminalState{id: debugPanelID, title: "Debug", status: c.debugStatusLine(), kind: panelDebug})
	if !focus {
		c.FocusEditor()
	}
}

// ensureDebugPanel shows the debug tile without stealing focus if it is
// already visible.
func (c *Core) ensureDebugPanel() {
	if !c.debugOpen() {
		c.showDebugPanel(false)
	}
}

// renderDebugTile draws the stack and variables inside the tile content rect.
func (c *Core) renderDebugTile(g *ui.Grid, x, y, w, h int, focused bool) {
	th := &c.theme
	for row := 0; row < h; row++ {
		index := c.debug.top + row
		if index >= len(c.debug.rows) {
			break
		}
		r := &c.debug.rows[index]
		st := th.Text
		marker := "  "
		switch r.kind {
		case debugRowHeader:
			st = th.StatusDim
			marker = ""
		case debugRowFrame:
			if r.frameID == c.debug.frameID {
				st = th.Status
			}
		}
		if index == c.debug.selected && r.kind != debugRowHeader {
			st = th.Selection
			if focused {
				st.Attr |= ui.Reverse
			}
		}
		g.Fill(x, y+row, w, 1, ' ', st)
		cx := x + 1
		for range r.depth {
			cx = g.Text(cx, y+row, x+w, "  ", st)
		}
		if r.expandable {
			if r.expanded {
				marker = "▾ "
			} else {
				marker = "▸ "
			}
		}
		cx = g.Text(cx, y+row, x+w, marker, st)
		g.Text(cx, y+row, x+w, r.label, st)
	}
	if len(c.debug.rows) == 0 {
		hint := "F5 starts debugging"
		switch c.debug.state {
		case DebugStarting:
			hint = "launching adapter…"
		case DebugRunning:
			hint = "program running"
		case DebugTerminated:
			hint = c.debug.message
			if hint == "" {
				hint = c.debug.reason
			}
			if hint == "" {
				hint = "session ended"
			}
		}
		g.Text(x+1, y, x+w, hint, th.StatusDim)
	}
}

// debugTileMouse handles clicks and the wheel inside the debug tile.
func (c *Core) debugTileMouse(panel *terminalState, x, y, w, h int, m Mouse) {
	if m.Action == Press || m.Action == Context {
		c.FocusTerminal(panel.id)
	}
	switch m.Action {
	case WheelUp:
		c.debug.top = max(c.debug.top-wheelStep, 0)
	case WheelDown:
		c.debug.top = min(c.debug.top+wheelStep, max(len(c.debug.rows)-1, 0))
	case Press:
		row := m.Y - y
		index := c.debug.top + row
		if row >= 0 && row < max(h-1, 0) && index >= 0 && index < len(c.debug.rows) {
			c.debug.selected = index
			c.followDebugSelection()
			if c.debug.rows[index].kind != debugRowHeader {
				c.debugActivate()
			}
		}
	}
}
