package core

import (
	"fmt"

	"github.com/DmitriiTrifonov/ezh/internal/term"
	"github.com/DmitriiTrifonov/ezh/internal/ui"
)

type terminalState struct {
	id     string
	title  string
	status string
	frame  term.Frame
}

// ShowTerminal makes an agent's terminal the shared session view.
func (c *Core) ShowTerminal(id, title string, frame term.Frame) {
	c.terminal = terminalState{id: id, title: title, status: " AGENT " + title, frame: frame}
	c.detachPrefix = false
}

// UpdateTerminal replaces the visible terminal screen with an immutable
// snapshot. Output for a hidden terminal is ignored by the view.
func (c *Core) UpdateTerminal(id string, frame term.Frame) {
	if c.terminal.id == id {
		c.terminal.frame = frame
	}
}

// TerminalExited returns to the editor when the visible agent finishes, so
// keys stop going to a dead PTY. The final screen is not lost: ShowTerminal
// brings it back (ezh agent show). It returns false when another view is
// active.
func (c *Core) TerminalExited(id string, code int) bool {
	if c.terminal.id != id {
		return false
	}
	c.HideTerminal()
	switch {
	case code == 0:
		c.info(fmt.Sprintf("agent %s exited; ezh agent show %s opens its final screen", id, id))
	case code > 0:
		c.fail(fmt.Sprintf("agent %s exited with code %d; ezh agent show %s opens its final screen", id, code, id))
	default:
		c.fail(fmt.Sprintf("agent %s was stopped; ezh agent show %s opens its final screen", id, id))
	}
	return true
}

// HideTerminal returns to the editor without stopping the agent.
func (c *Core) HideTerminal() {
	c.terminal.id = ""
	c.detachPrefix = false
}

// ActiveTerminal returns the agent whose terminal is visible.
func (c *Core) ActiveTerminal() (string, bool) {
	return c.terminal.id, c.terminal.id != ""
}

// TerminalSize is the PTY size that fits the current UI.
func (c *Core) TerminalSize() (int, int) {
	return max(c.w, 1), max(c.h-1, 1)
}

// TerminalKey handles session-wide keys while an agent terminal is visible.
// It returns false when the key should be written to the PTY.
func (c *Core) TerminalKey(key string) bool {
	if key == "<F10>" {
		c.detachPrefix = false
		c.HideTerminal()
		return true
	}
	if c.detachPrefix {
		c.detachPrefix = false
		switch key {
		// The command key is typed after Ctrl-q, possibly in the same
		// non-Latin layout as the agent input (ф is the A key, в the D key).
		case "d", "D", "в", "В":
			c.detach = true
		case "a", "A", "ф", "Ф":
			c.HideTerminal()
		default:
			return false
		}
		return true
	}
	if key == "<C-q>" {
		c.detachPrefix = true
		return true
	}
	return false
}

func (c *Core) renderTerminal(g *ui.Grid) ui.Cursor {
	f := &c.terminal.frame
	rows := max(g.H-1, 0)
	for y := 0; y < min(rows, f.Height); y++ {
		for x := 0; x < min(g.W, f.Width); x++ {
			cell := f.Cells[y*f.Width+x]
			g.Set(x, y, cell.Ch, cell.Style)
		}
	}
	g.Fill(0, rows, g.W, 1, ' ', c.theme.Status)
	g.Text(0, rows, g.W, c.terminal.status, c.theme.Status)
	hint := "F10 / Ctrl-q a: editor · Ctrl-q d: detach "
	g.Text(max(g.W-len(hint), 0), rows, g.W, hint, c.theme.StatusDim)
	cur := ui.Cursor{Shape: ui.CursorHidden}
	if f.CursorVisible && f.CursorX >= 0 && f.CursorX < g.W && f.CursorY >= 0 && f.CursorY < rows {
		cur = ui.Cursor{X: f.CursorX, Y: f.CursorY, Shape: ui.CursorBar}
	}
	return cur
}
