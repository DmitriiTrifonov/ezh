package core

import (
	"github.com/DmitriiTrifonov/ezh/internal/ui"
)

// renderDebug draws the debugger sidebar in the left column.
func (c *Core) renderDebug(g *ui.Grid) {
	width := c.debugWidth()
	if width == 0 {
		return
	}
	th := &c.theme
	g.Fill(0, 0, width, g.H, ' ', th.StatusDim)
	titleStyle := th.Status
	if c.debug.focused {
		titleStyle = th.ModeNormal
	}
	g.Fill(0, 0, width, 1, ' ', titleStyle)
	title := " Debug "
	switch c.debug.state {
	case DebugStarting:
		title = " Debug · starting "
	case DebugRunning:
		title = " Debug · running "
	case DebugPaused:
		title = " Debug · paused "
	case DebugTerminated:
		title = " Debug · stopped "
	}
	g.Text(0, 0, width, title, titleStyle)
	for y := 1; y < g.H-2; y++ {
		index := c.debug.top + y - 1
		if index >= len(c.debug.rows) {
			break
		}
		row := &c.debug.rows[index]
		st := th.Text
		marker := "  "
		switch row.kind {
		case debugRowHeader:
			st = th.StatusDim
			marker = ""
		case debugRowFrame:
			if row.frameID == c.debug.frameID {
				st = th.Status
			}
		}
		if index == c.debug.selected && row.kind != debugRowHeader {
			st = th.Selection
			if c.debug.focused {
				st.Attr |= ui.Reverse
			}
		}
		g.Fill(0, y, width, 1, ' ', st)
		x := 1
		for range row.depth {
			x = g.Text(x, y, width, "  ", st)
		}
		if row.expandable {
			if row.expanded {
				marker = "▾ "
			} else {
				marker = "▸ "
			}
		}
		x = g.Text(x, y, width, marker, st)
		g.Text(x, y, width, row.label, st)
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
		g.Text(1, 1, width, hint, th.StatusDim)
	}
	footer := " F5 continue · F10 over "
	if c.debug.visible && c.debug.focused {
		footer = " Enter open · q hide "
	}
	g.Text(0, g.H-2, width, footer, th.StatusDim)
	for y := 0; y < g.H; y++ {
		g.Set(width, y, '│', th.StatusDim)
	}
}

// debugMouse handles clicks and the wheel inside the debug sidebar.
func (c *Core) debugMouse(m Mouse) bool {
	width := c.debugWidth()
	if width == 0 || m.X < 0 || m.X >= width {
		return false
	}
	c.debug.focused = true
	c.project.focused = false
	switch m.Action {
	case WheelUp:
		c.debug.top = max(c.debug.top-wheelStep, 0)
	case WheelDown:
		c.debug.top = min(c.debug.top+wheelStep, max(len(c.debug.rows)-1, 0))
	case Press:
		index := c.debug.top + m.Y - 1
		if m.Y > 0 && index >= 0 && index < len(c.debug.rows) {
			c.debug.selected = index
			c.followDebugSelection()
			if c.debug.rows[index].kind != debugRowHeader {
				c.debugActivate()
			}
		}
	}
	return true
}
