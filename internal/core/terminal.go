package core

import (
	"fmt"
	"strings"

	"github.com/DmitriiTrifonov/ezh/internal/term"
	"github.com/DmitriiTrifonov/ezh/internal/ui"
)

type terminalState struct {
	id        string
	title     string
	status    string
	frame     term.Frame
	scrolled  bool
	scrollTop int
}

// TerminalPanelSize is the PTY size of one visible panel.
type TerminalPanelSize struct {
	ID     string
	Width  int
	Height int
}

// ShowTerminal shows an agent beside the editor and focuses its panel.
func (c *Core) ShowTerminal(id, title string, frame term.Frame) {
	c.chat.active = false
	state := terminalState{id: id, title: title, status: " AGENT " + title, frame: frame}
	found := false
	for i := range c.terminals {
		if c.terminals[i].id == id {
			c.terminals[i] = state
			found = true
			break
		}
	}
	if !found {
		c.terminals = append(c.terminals, state)
	}
	c.terminal = state
	c.lastTerminalID = id
	c.detachPrefix = false
}

// UpdateTerminal replaces a visible terminal screen with an immutable
// snapshot. Output for a hidden terminal is ignored by the view.
func (c *Core) UpdateTerminal(id string, frame term.Frame) {
	for i := range c.terminals {
		if c.terminals[i].id == id {
			c.terminals[i].frame = frame
			c.terminals[i].scrolled = frame.Scrolled
			c.terminals[i].scrollTop = frame.ScrollTop
		}
	}
	if c.terminal.id == id {
		c.terminal.frame = frame
		c.terminal.scrolled = frame.Scrolled
		c.terminal.scrollTop = frame.ScrollTop
	}
}

// TerminalExited returns focus to the editor when the focused agent finishes.
// Its final screen remains visible and can be focused again with agent show.
func (c *Core) TerminalExited(id string, code int) bool {
	for i := range c.terminals {
		if c.terminals[i].id == id {
			switch {
			case code > 0:
				c.terminals[i].status = fmt.Sprintf(" AGENT %s [exited %d] ", c.terminals[i].title, code)
			case code < 0:
				c.terminals[i].status = " AGENT " + c.terminals[i].title + " [stopped] "
			default:
				c.terminals[i].status = " AGENT " + c.terminals[i].title + " [exited] "
			}
		}
	}
	if c.terminal.id != id {
		return false
	}
	c.terminal.id = ""
	c.detachPrefix = false
	if c.terminalFull {
		c.terminalFull = false
		c.terminalLayoutDirty = true
	}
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

// HideTerminal closes the focused panel without stopping its process.
func (c *Core) HideTerminal() {
	id := c.terminal.id
	if id == "" {
		return
	}
	for i := range c.terminals {
		if c.terminals[i].id == id {
			c.terminals = append(c.terminals[:i], c.terminals[i+1:]...)
			break
		}
	}
	c.terminal.id = ""
	c.terminalFull = false
	c.terminalLayoutDirty = true
	c.lastTerminalID = ""
	c.detachPrefix = false
}

// CloseTerminal removes an agent's panel whether or not the editor has focus.
// :agent close stops the process instead of keeping its final screen, so the
// freed space returns to the editor even when keys were going to the buffer.
func (c *Core) CloseTerminal(id string) bool {
	index := c.terminalIndex(id)
	if index < 0 {
		return false
	}
	c.terminals = append(c.terminals[:index], c.terminals[index+1:]...)
	if c.terminal.id == id {
		c.terminal.id = ""
		c.detachPrefix = false
		c.terminalFull = false
	}
	if c.lastTerminalID == id {
		c.lastTerminalID = ""
	}
	c.terminalLayoutDirty = true
	return true
}

// FocusEditor leaves all terminal panels visible but sends keys to the editor.
// A full-screen panel shrinks back into the tiled layout.
func (c *Core) FocusEditor() {
	c.terminal.id = ""
	if c.terminalFull {
		c.terminalFull = false
		c.terminalLayoutDirty = true
	}
	c.detachPrefix = false
}

// FocusTerminal focuses a visible panel without changing its screen.
func (c *Core) FocusTerminal(id string) {
	for _, panel := range c.terminals {
		if panel.id == id {
			c.terminal = panel
			c.lastTerminalID = id
			if c.terminalFull {
				c.terminalLayoutDirty = true
			}
			return
		}
	}
}

// FocusNextTerminal cycles through visible panels.
func (c *Core) FocusNextTerminal() bool {
	if len(c.terminals) == 0 {
		return false
	}
	index := 0
	for i, panel := range c.terminals {
		if panel.id == c.terminal.id {
			index = (i + 1) % len(c.terminals)
			break
		}
	}
	c.terminal = c.terminals[index]
	c.lastTerminalID = c.terminal.id
	c.terminalLayoutDirty = true
	return true
}

// ToggleTerminalFull expands the focused panel to the whole screen and back.
// It reports whether a panel was available to expand.
func (c *Core) ToggleTerminalFull() bool {
	if c.terminalFull {
		c.terminalFull = false
		c.terminalLayoutDirty = true
		return true
	}
	if len(c.terminals) == 0 {
		return false
	}
	index := -1
	if c.terminal.id != "" {
		index = c.terminalIndex(c.terminal.id)
	} else if c.lastTerminalID != "" {
		index = c.terminalIndex(c.lastTerminalID)
	}
	if index < 0 {
		index = 0
	}
	c.terminal = c.terminals[index]
	c.lastTerminalID = c.terminal.id
	c.terminalFull = true
	c.terminalLayoutDirty = true
	c.detachPrefix = false
	return true
}

// TakeTerminalLayoutChange reports whether the tiled area changed since the
// last call, so the server can resize the PTYs.
func (c *Core) TakeTerminalLayoutChange() bool {
	changed := c.terminalLayoutDirty
	c.terminalLayoutDirty = false
	return changed
}

func (c *Core) terminalIndex(id string) int {
	for i := range c.terminals {
		if c.terminals[i].id == id {
			return i
		}
	}
	return -1
}

// fullTerminalIndex is the panel shown full screen, or -1 in the tiled layout.
func (c *Core) fullTerminalIndex() int {
	if !c.terminalFull || c.terminal.id == "" {
		return -1
	}
	return c.terminalIndex(c.terminal.id)
}

// ActiveTerminal returns the agent whose terminal has keyboard focus.
func (c *Core) ActiveTerminal() (string, bool) {
	return c.terminal.id, c.terminal.id != ""
}

// TerminalViewport returns the absolute scrollback row to snapshot, or -1 for
// the live terminal screen.
func (c *Core) TerminalViewport(id string) (int, bool) {
	for _, panel := range c.terminals {
		if panel.id == id {
			if !panel.scrolled {
				return -1, true
			}
			return panel.scrollTop, true
		}
	}
	return 0, false
}

// TerminalMouse is a wheel event the agent's application asked to handle
// itself by enabling mouse reporting.
type TerminalMouse struct {
	ID   string
	X, Y int // zero-based cells inside the PTY
	Up   bool
	SGR  bool
}

// TakeTerminalMouse returns the wheel event to forward to an agent app, if any.
func (c *Core) TakeTerminalMouse() (TerminalMouse, bool) {
	if c.terminalMouseReq == nil {
		return TerminalMouse{}, false
	}
	ev := *c.terminalMouseReq
	c.terminalMouseReq = nil
	return ev, true
}

// forwardTerminalWheel queues a wheel event for the app instead of scrolling
// ezh's own history. Apps in the alternate screen have no history to scroll,
// so their own transcript is the only scrollback there is.
func (c *Core) forwardTerminalWheel(panel *terminalState, x, y int, action MouseAction) bool {
	f := panel.frame
	if !f.Mouse || f.Width <= 0 || f.Height <= 0 {
		return false
	}
	c.terminalMouseReq = &TerminalMouse{
		ID:  panel.id,
		X:   min(max(x, 0), f.Width-1),
		Y:   min(max(y, 0), f.Height-1),
		Up:  action == WheelUp,
		SGR: f.MouseSGR,
	}
	return true
}

func (c *Core) scrollTerminal(id string, delta int) {
	for i := range c.terminals {
		if c.terminals[i].id != id {
			continue
		}
		panel := &c.terminals[i]
		top := panel.frame.HistoryRows
		if panel.scrolled {
			top = panel.scrollTop
		}
		top = min(max(top+delta, 0), panel.frame.HistoryRows)
		panel.scrolled = top < panel.frame.HistoryRows
		panel.scrollTop = top
		if c.terminal.id == id {
			c.terminal.scrolled = panel.scrolled
			c.terminal.scrollTop = top
		}
		return
	}
}

func (c *Core) terminalWidth() int {
	width := c.terminalExtent
	if width == 0 {
		width = max(c.w/3, 20)
	}
	return min(max(width, 8), max(c.w-12, 1))
}

func (c *Core) terminalHeight() int {
	height := c.terminalExtent
	if height == 0 {
		height = max(c.h/3, 5)
	}
	return min(max(height, 3), max(c.h-5, 1))
}

func (c *Core) editorArea() (int, int, int, int) {
	if len(c.terminals) == 0 {
		return 0, 0, c.w, c.h
	}
	switch c.terminalDirection {
	case "left":
		width := c.terminalWidth()
		return width + 1, 0, max(c.w-width-1, 1), c.h
	case "top":
		height := c.terminalHeight()
		return 0, height + 1, c.w, max(c.h-height-1, 1)
	case "bottom":
		height := c.terminalHeight()
		return 0, 0, c.w, max(c.h-height-1, 1)
	default:
		width := c.terminalWidth()
		return 0, 0, max(c.w-width-1, 1), c.h
	}
}

func (c *Core) terminalRect(index int) (int, int, int, int) {
	n := len(c.terminals)
	switch c.terminalDirection {
	case "left", "right":
		width := c.terminalWidth()
		x := 0
		if c.terminalDirection == "right" {
			x = c.w - width
		}
		y := index * c.h / n
		next := (index + 1) * c.h / n
		return x, y, width, max(next-y, 1)
	default:
		height := c.terminalHeight()
		y := 0
		if c.terminalDirection == "bottom" {
			y = c.h - height
		}
		x := index * c.w / n
		next := (index + 1) * c.w / n
		return x, y, max(next-x, 1), height
	}
}

// TerminalSizes returns the current size of every visible PTY. A full-screen
// panel is the only visible one while it is expanded.
func (c *Core) TerminalSizes() []TerminalPanelSize {
	if index := c.fullTerminalIndex(); index >= 0 {
		return []TerminalPanelSize{{ID: c.terminals[index].id, Width: max(c.w, 1), Height: max(c.h-1, 1)}}
	}
	out := make([]TerminalPanelSize, len(c.terminals))
	for i, panel := range c.terminals {
		_, _, w, h := c.terminalRect(i)
		out[i] = TerminalPanelSize{ID: panel.id, Width: max(w, 1), Height: max(h-1, 1)}
	}
	return out
}

// TerminalSize is the PTY size of the focused panel.
func (c *Core) TerminalSize() (int, int) {
	if c.fullTerminalIndex() >= 0 {
		return max(c.w, 1), max(c.h-1, 1)
	}
	for i, panel := range c.terminals {
		if panel.id == c.terminal.id {
			_, _, w, h := c.terminalRect(i)
			return max(w, 1), max(h-1, 1)
		}
	}
	return 80, 24
}

// SetTerminalDirection moves all agent panels around the editor.
func (c *Core) SetTerminalDirection(direction string) error {
	switch direction {
	case "left", "right", "top", "bottom":
		if c.terminalDirection != direction {
			c.terminalDirection = direction
			c.terminalLayoutDirty = true
		}
		return nil
	}
	return fmt.Errorf("agent tile must be left, right, top or bottom")
}

// ResizeTerminal changes the shared panel width or height by delta cells.
func (c *Core) ResizeTerminal(delta int) {
	if c.terminalDirection == "left" || c.terminalDirection == "right" {
		if c.terminalExtent == 0 {
			c.terminalExtent = c.terminalWidth()
		}
	} else if c.terminalExtent == 0 {
		c.terminalExtent = c.terminalHeight()
	}
	c.terminalExtent = max(c.terminalExtent+delta, 3)
	c.terminalLayoutDirty = true
}

// TerminalKey handles session-wide keys while an agent terminal is focused.
// It returns false when the key should be written to the PTY.
func (c *Core) TerminalKey(key string) bool {
	if key == "<F10>" {
		c.FocusEditor()
		return true
	}
	if key == "<S-PgUp>" || key == "<S-PgDn>" {
		delta := max(c.terminal.frame.Height-1, 1)
		if key == "<S-PgUp>" {
			delta = -delta
		}
		c.scrollTerminal(c.terminal.id, delta)
		c.detachPrefix = false
		return true
	}
	if c.detachPrefix {
		c.detachPrefix = false
		switch key {
		case "d", "D", "в", "В":
			c.detach = true
		case "a", "A", "ф", "Ф":
			c.HideTerminal()
		case "i", "I", "ш", "Ш":
			c.FocusNextTerminal()
		case "f", "F", "а", "А":
			if !c.ToggleTerminalFull() {
				c.fail("no visible agent panels")
			}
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

func (c *Core) renderTerminalPanel(g *ui.Grid, panel *terminalState, x, y, w, h int, focused bool) ui.Cursor {
	g.Fill(x, y, w, h, ' ', c.theme.Text)
	f := &panel.frame
	rows := max(h-1, 0)
	for row := 0; row < min(rows, f.Height); row++ {
		for col := 0; col < min(w, f.Width); col++ {
			cell := f.Cells[row*f.Width+col]
			g.Set(x+col, y+row, cell.Ch, cell.Style)
		}
	}
	statusStyle := c.theme.Status
	if focused {
		statusStyle = c.theme.ModeNormal
	}
	g.Fill(x, y+rows, w, 1, ' ', statusStyle)
	statusEnd := g.Text(x, y+rows, x+w, panel.status, statusStyle)
	if panel.scrolled {
		statusEnd = g.Text(x, y+rows, x+w, " SCROLLBACK ", statusStyle)
		statusEnd = g.Text(statusEnd, y+rows, x+w, panel.title, statusStyle)
	}
	if focused {
		hint := "F10 editor · Ctrl-q a hide · Ctrl-q f full "
		if c.terminalFull {
			hint = "F10 editor · Ctrl-q f tile "
		}
		if panel.scrolled {
			hint = "Shift-PgDn live · F10 editor "
		}
		hintWidth := ui.TextWidth(hint)
		if statusEnd-x+hintWidth+1 <= w {
			g.Text(x+w-hintWidth, y+rows, x+w, hint, statusStyle)
		}
	}
	cur := ui.Cursor{Shape: ui.CursorHidden}
	if focused && !panel.scrolled && f.CursorVisible && f.CursorX >= 0 && f.CursorX < w && f.CursorY >= 0 && f.CursorY < rows {
		cur = ui.Cursor{X: x + f.CursorX, Y: y + f.CursorY, Shape: ui.CursorBar}
	}
	return cur
}

func (c *Core) terminalMouse(m Mouse) bool {
	if len(c.terminals) == 0 {
		return false
	}
	if c.terminalFull {
		if index := c.fullTerminalIndex(); index < 0 {
			c.terminalFull = false
		} else {
			panel := &c.terminals[index]
			if m.Action == WheelUp || m.Action == WheelDown {
				if !c.forwardTerminalWheel(panel, m.X, m.Y, m.Action) {
					delta := wheelStep
					if m.Action == WheelUp {
						delta = -delta
					}
					c.scrollTerminal(panel.id, delta)
				}
			}
			return true
		}
	}
	if c.resizingTerminal {
		if m.Action == Release {
			c.resizingTerminal = false
			return true
		}
		if m.Action == Drag {
			switch c.terminalDirection {
			case "left":
				c.terminalExtent = m.X
			case "right":
				c.terminalExtent = c.w - m.X
			case "top":
				c.terminalExtent = m.Y
			case "bottom":
				c.terminalExtent = c.h - m.Y
			}
			return true
		}
	}
	separatorX, separatorY := -1, -1
	switch c.terminalDirection {
	case "left":
		separatorX = c.terminalWidth()
	case "right":
		separatorX = c.w - c.terminalWidth() - 1
	case "top":
		separatorY = c.terminalHeight()
	case "bottom":
		separatorY = c.h - c.terminalHeight() - 1
	}
	if m.Action == Press && (m.X == separatorX || m.Y == separatorY) {
		c.resizingTerminal = true
		return true
	}
	for i := range c.terminals {
		panel := &c.terminals[i]
		x, y, w, h := c.terminalRect(i)
		if m.X >= x && m.X < x+w && m.Y >= y && m.Y < y+h {
			if m.Action == Press || m.Action == Context {
				c.FocusTerminal(panel.id)
			}
			if m.Action == WheelUp || m.Action == WheelDown {
				c.FocusTerminal(panel.id)
				if c.forwardTerminalWheel(panel, m.X-x, m.Y-y, m.Action) {
					return true
				}
				delta := wheelStep
				if m.Action == WheelUp {
					delta = -delta
				}
				c.scrollTerminal(panel.id, delta)
			}
			return true
		}
	}
	return false
}

func terminalDirectionName(direction string) string {
	if direction == "" {
		return "right"
	}
	return direction
}

func parseTerminalResize(arg string) (int, error) {
	var delta int
	_, err := fmt.Sscanf(strings.TrimSpace(arg), "%d", &delta)
	if err != nil || delta == 0 {
		return 0, fmt.Errorf("usage: :agent resize <cells>")
	}
	return delta, nil
}
