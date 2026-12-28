package core

import (
	"fmt"
	"strings"

	"github.com/DmitriiTrifonov/ezh/internal/config"
	"github.com/DmitriiTrifonov/ezh/internal/term"
	"github.com/DmitriiTrifonov/ezh/internal/ui"
)

// panelKind is what a tile shows: a PTY screen or an IDE component.
type panelKind uint8

const (
	panelTerminal panelKind = iota
	panelProject
	panelDebug
	panelGit
	panelChat
	panelProblems
	panelCommit
	panelTest
	panelDB
	panelKindCount
)

type terminalPos struct {
	row, col int
}

type terminalSelection struct {
	start, end terminalPos
	active     bool
	dragging   bool
}

func terminalPosLess(a, b terminalPos) bool {
	return a.row < b.row || (a.row == b.row && a.col < b.col)
}

func (s terminalSelection) contains(row, col int) bool {
	if !s.active {
		return false
	}
	a, b := s.start, s.end
	if terminalPosLess(b, a) {
		a, b = b, a
	}
	pos := terminalPos{row: row, col: col}
	return !terminalPosLess(pos, a) && !terminalPosLess(b, pos)
}

type terminalState struct {
	id        string
	title     string
	status    string
	kind      panelKind
	side      string
	tabbed    bool
	frame     term.Frame
	scrolled  bool
	scrollTop int
	sel       terminalSelection
}

const (
	dockLeft = iota
	dockRight
	dockTop
	dockBottom
)

func dockIndex(side string) int {
	switch side {
	case "left":
		return dockLeft
	case "top":
		return dockTop
	case "bottom":
		return dockBottom
	default:
		return dockRight
	}
}

func defaultTileSides(t config.Tiles) [panelKindCount]string {
	def := config.DefaultTiles()
	pick := func(v, fallback string) string {
		switch v {
		case "left", "right", "top", "bottom":
			return v
		}
		return fallback
	}
	return [panelKindCount]string{
		panelTerminal: pick(t.Terminal, def.Terminal),
		panelProject:  pick(t.Project, def.Project),
		panelDebug:    pick(t.Debug, def.Debug),
		panelGit:      pick(t.Git, def.Git),
		panelChat:     pick(t.Chat, def.Chat),
		panelProblems: pick(t.Problems, def.Problems),
		panelCommit:   pick(t.Commit, def.Commit),
		panelTest:     pick(t.Test, def.Test),
		panelDB:       pick(t.DB, def.DB),
	}
}

func (c *Core) panelSide(panel terminalState) string {
	switch panel.side {
	case "left", "right", "top", "bottom":
		return panel.side
	}
	if int(panel.kind) < len(c.tileSides) && c.tileSides[panel.kind] != "" {
		return c.tileSides[panel.kind]
	}
	return terminalDirectionName(c.terminalDirection)
}

// collapsedPanel is an agent panel the user hid but did not stop. The status
// bar shows it so it can be reopened with a click.
type collapsedPanel struct {
	id    string
	title string
}

// collapsedHit is the status-bar cell range of one collapsed panel.
type collapsedHit struct {
	start, end int
	id         string
}

// TerminalPanelSize is the PTY size of one visible panel.
type TerminalPanelSize struct {
	ID     string
	Width  int
	Height int
}

// ShowTerminal shows an agent beside the editor and focuses its panel.
func (c *Core) ShowTerminal(id, title string, frame term.Frame) {
	c.showPanel(terminalState{id: id, title: title, status: " AGENT " + title, kind: panelTerminal, frame: frame})
}

// showPanel adds or replaces a visible panel and focuses it.
func (c *Core) showPanel(state terminalState) {
	index := c.terminalIndex(state.id)
	if state.side == "" {
		if index >= 0 {
			state.side = c.terminals[index].side
		} else {
			state.side = c.panelSide(state)
		}
	}
	if index >= 0 {
		state.tabbed = state.tabbed || c.terminals[index].tabbed
		c.terminals[index] = state
	} else {
		c.terminals = append(c.terminals, state)
		c.terminalLayoutDirty = true
	}
	if !state.tabbed {
		for i, panel := range c.terminals {
			if i != index && panel.id != state.id && panel.tabbed && isAgentPanel(panel) && c.panelSide(panel) == c.panelSide(state) {
				state.tabbed = true
				c.terminals[c.terminalIndex(state.id)].tabbed = true
				break
			}
		}
	}
	if state.tabbed {
		c.agentTabActive[dockIndex(c.panelSide(state))] = state.id
		c.terminalLayoutDirty = true
	}
	c.collapsed = removeCollapsed(c.collapsed, state.id)
	c.terminal = state
	c.lastTerminalID = state.id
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

// TerminalExited closes the agent's panel and returns focus to the editor when
// it finishes. Its final screen stays reachable with `ezh agent show`. It
// reports the exit only when it actually closed a visible panel, so an
// intentional `:agent close` keeps its own "closed" message.
func (c *Core) TerminalExited(id string, code int) bool {
	closed := c.CloseTerminal(id)
	if !closed {
		return false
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

// HideTerminal collapses the focused panel without stopping its process. It
// moves into the status bar, from where a click reopens it.
func (c *Core) HideTerminal() {
	c.collapseTerminal(c.terminal.id)
}

// collapseTerminal moves a visible panel into the collapsed bar. It reports
// whether the panel was visible.
func (c *Core) collapseTerminal(id string) bool {
	index := c.terminalIndex(id)
	if index < 0 {
		return false
	}
	panel := c.terminals[index]
	c.collapsed = removeCollapsed(c.collapsed, panel.id)
	c.collapsed = append(c.collapsed, collapsedPanel{id: panel.id, title: panel.title})
	if panel.kind == panelChat && c.chat.id == id {
		c.chat.active = false
	}
	if panel.tabbed {
		c.agentTabActive[dockIndex(c.panelSide(panel))] = ""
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

func removeCollapsed(list []collapsedPanel, id string) []collapsedPanel {
	for i := range list {
		if list[i].id == id {
			return append(list[:i], list[i+1:]...)
		}
	}
	return list
}

// CloseTerminal removes an agent's panel whether or not the editor has focus.
// :agent close stops the process instead of keeping its final screen, so the
// freed space returns to the editor even when keys were going to the buffer.
func (c *Core) CloseTerminal(id string) bool {
	c.clearAgentSessionAuto(id)
	c.collapsed = removeCollapsed(c.collapsed, id)
	delete(c.chatSnapshots, id)
	if c.chat.id == id {
		c.chat.active = false
	}
	index := c.terminalIndex(id)
	if index < 0 {
		return false
	}
	panel := c.terminals[index]
	if panel.tabbed {
		c.agentTabActive[dockIndex(c.panelSide(panel))] = ""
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
	index := c.terminalIndex(id)
	if index < 0 {
		return
	}
	panel := c.terminals[index]
	if panel.kind == panelChat && c.chat.id != id {
		c.agentReq = &AgentRequest{Action: AgentShow, ID: id}
		return
	}
	if panel.tabbed {
		c.selectAgentTab(id)
		index = c.terminalIndex(id)
		panel = c.terminals[index]
	}
	c.terminal = panel
	c.lastTerminalID = id
	if c.terminalFull || panel.tabbed {
		c.terminalLayoutDirty = true
	}
}

// toggleComponentTile implements the IDEA-style tool window cycle: a hidden
// tile opens through open, a visible tile takes focus, and the focused tile
// collapses back into the bar.
func (c *Core) toggleComponentTile(id string, open func()) {
	if c.terminalIndex(id) >= 0 {
		if c.terminal.id == id {
			c.collapseTerminal(id)
		} else {
			c.FocusTerminal(id)
		}
		return
	}
	open()
}

// toggleTileSlot runs the Space 1..9 leader: 1 project, 2 structure (not
// implemented yet), 3 problems, 4 git, 5 commit, 6 debug, 7 tests, 8 database
// and 9 the chat/agent terminal tile.
func (c *Core) toggleTileSlot(digit int) {
	switch digit {
	case 1:
		c.toggleProject()
	case 2:
		// The structure view is not a tile yet; skip the slot gracefully.
		c.info("Space 2: no structure view yet")
	case 3:
		c.toggleComponentTile(problemsPanelID, c.openProblems)
	case 4:
		c.toggleComponentTile(gitPanelID, func() { c.openGitLog("") })
	case 5:
		c.toggleComponentTile(commitPanelID, func() { c.openCommit("") })
	case 6:
		c.toggleDebugPanel()
	case 7:
		c.toggleComponentTile(testPanelID, func() { c.showTestPanel(true) })
	case 8:
		c.toggleComponentTile(dbPanelID, c.dbOpenTile)
	case 9:
		c.toggleAgentTile()
	}
}

// toggleAgentTile focuses, collapses or reopens the chat/agent terminal tile
// without starting an agent when none exists.
func (c *Core) toggleAgentTile() {
	if c.chat.id != "" {
		if c.terminalIndex(c.chat.id) >= 0 {
			if c.chatFocused() {
				c.collapseTerminal(c.chat.id)
			} else {
				c.FocusTerminal(c.chat.id)
			}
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
	c.info("no chat or terminal panel; start an agent with :agent run")
}

// tileSlotDigit maps a key to its Space leader tool window digit.
func tileSlotDigit(key string) (int, bool) {
	switch key {
	case "1":
		return 1, true
	case "2":
		return 2, true
	case "3":
		return 3, true
	case "4":
		return 4, true
	case "5":
		return 5, true
	case "6":
		return 6, true
	case "7":
		return 7, true
	case "8":
		return 8, true
	case "9":
		return 9, true
	}
	return 0, false
}

// componentTileLeader reports whether a focused component tile uses Space as
// a leader key. Tiles with text input (chat, commit, the db query editor and
// the git branch form) need the real Space key, so those keep it.
func componentTileLeader(c *Core) bool {
	switch c.terminal.kind {
	case panelChat, panelCommit:
		return false
	case panelDB:
		return !c.db.editing
	case panelGit:
		return !c.git.branchForm.active
	}
	return true
}

// componentLeaderKey consumes the digit of a Space leader pressed inside a
// focused component tile and reports whether the key was handled.
func (c *Core) componentLeaderKey(key string) bool {
	if digit, ok := tileSlotDigit(key); ok {
		c.toggleTileSlot(digit)
		return true
	}
	return false
}

// FocusNextTerminal cycles through visible panels.
func (c *Core) FocusNextTerminal() bool {
	current := c.terminalIndex(c.terminal.id)
	for step := 1; step <= len(c.terminals); step++ {
		index := (current + step + len(c.terminals)) % len(c.terminals)
		if !c.panelVisible(index) {
			continue
		}
		c.FocusTerminal(c.terminals[index].id)
		return true
	}
	return false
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
	if c.terminals[index].tabbed {
		c.selectAgentTab(c.terminals[index].id)
		index = c.terminalIndex(c.terminals[index].id)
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

// ActivePTY returns the agent whose PTY panel has keyboard focus.
func (c *Core) ActivePTY() (string, bool) {
	if c.inCmd || c.palette.kind != 0 || c.question.active || c.approval.active || c.wrapPrompt.active || c.merge.active {
		return "", false
	}
	return c.terminal.id, c.terminal.id != "" && c.terminal.kind == panelTerminal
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

// TerminalMouse is a mouse event the agent's application asked to handle
// itself by enabling mouse reporting.
type TerminalMouse struct {
	ID      string
	X, Y    int  // zero-based cells inside the PTY
	Button  int  // 0 left, 1 middle, 2 right; a wheel event uses 64 (up) / 65 (down)
	Release bool // the button was released
	Motion  bool // the pointer moved while a button was held
	Wheel   bool // a wheel event
	SGR     bool
}

// TakeTerminalMouse returns the mouse event to forward to an agent app, if any.
func (c *Core) TakeTerminalMouse() (TerminalMouse, bool) {
	if c.terminalMouseReq == nil {
		return TerminalMouse{}, false
	}
	ev := *c.terminalMouseReq
	c.terminalMouseReq = nil
	return ev, true
}

// forwardTerminalMouse queues a mouse event for the app instead of handling it
// in ezh. It reports whether the app consumes the mouse. Apps in the alternate
// screen have no history to scroll, so their own transcript is the only
// scrollback there is.
func (c *Core) forwardTerminalMouse(panel *terminalState, x, y int, action MouseAction) bool {
	f := panel.frame
	if !f.Mouse || f.Width <= 0 || f.Height <= 0 {
		return false
	}
	x = min(max(x, 0), f.Width-1)
	y = min(max(y, 0), f.Height-1)
	ev := TerminalMouse{ID: panel.id, X: x, Y: y, SGR: f.MouseSGR}
	switch action {
	case WheelUp:
		ev.Wheel, ev.Button = true, 64
	case WheelDown:
		ev.Wheel, ev.Button = true, 65
	case Press:
		ev.Button = 0
	case Release:
		ev.Button, ev.Release = 0, true
	case Drag:
		if !f.MouseMotion {
			return false
		}
		ev.Button, ev.Motion = 0, true
	default:
		return false
	}
	c.terminalMouseReq = &ev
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
		panel.sel = terminalSelection{}
		if c.terminal.id == id {
			c.terminal.scrolled = panel.scrolled
			c.terminal.scrollTop = top
			c.terminal.sel = terminalSelection{}
		}
		return
	}
}

func (c *Core) scrollTerminalLive(id string) {
	for i := range c.terminals {
		if c.terminals[i].id != id {
			continue
		}
		panel := &c.terminals[i]
		panel.scrolled = false
		panel.scrollTop = panel.frame.HistoryRows
		panel.sel = terminalSelection{}
		if c.terminal.id == id {
			c.terminal.scrolled = false
			c.terminal.scrollTop = panel.scrollTop
			c.terminal.sel = terminalSelection{}
		}
		return
	}
}

type dockGeo struct {
	stripW             int
	hasLeft, hasRight  bool
	hasTop, hasBottom  bool
	leftW, rightW      int
	topH, bottomH      int
	midX, midW         int
	edX, edY, edW, edH int
}

func (c *Core) terminalWidth() int {
	return c.sideWidth(terminalDirectionName(c.terminalDirection), max(c.w-c.toolStripWidth(), 1))
}

func (c *Core) terminalHeight() int {
	return c.sideHeight(terminalDirectionName(c.terminalDirection), max(c.h, 1))
}

func (c *Core) sideWidth(side string, avail int) int {
	width := c.tileExtents[dockIndex(side)]
	if width == 0 && side == c.terminalDirection {
		width = c.terminalExtent
	}
	if width == 0 {
		width = max(avail/3, 20)
	}
	return min(max(width, 8), max(avail-12, 1))
}

func (c *Core) sideHeight(side string, avail int) int {
	height := c.tileExtents[dockIndex(side)]
	if height == 0 && side == c.terminalDirection {
		height = c.terminalExtent
	}
	if height == 0 {
		height = max(avail/3, 5)
	}
	return min(max(height, 3), max(avail-5, 1))
}

func (c *Core) dockGeometry() dockGeo {
	g := dockGeo{stripW: c.toolStripWidth()}
	cw := max(c.w-g.stripW, 1)
	ch := max(c.h, 1)
	for _, panel := range c.terminals {
		switch c.panelSide(panel) {
		case "left":
			g.hasLeft = true
		case "right":
			g.hasRight = true
		case "top":
			g.hasTop = true
		case "bottom":
			g.hasBottom = true
		}
	}
	if g.hasLeft {
		g.leftW = c.sideWidth("left", cw)
	}
	if g.hasRight {
		g.rightW = c.sideWidth("right", cw)
	}
	if g.hasLeft && g.hasRight && g.leftW+g.rightW+14 > cw {
		half := max((cw-14)/2, 8)
		if g.leftW > half {
			g.leftW = half
		}
		if g.rightW > half {
			g.rightW = half
		}
	}
	g.midX = g.stripW
	g.midW = cw
	if g.hasLeft {
		g.midX += g.leftW + 1
		g.midW = max(g.midW-g.leftW-1, 1)
	}
	if g.hasRight {
		g.midW = max(g.midW-g.rightW-1, 1)
	}
	if g.hasTop {
		g.topH = c.sideHeight("top", ch)
	}
	if g.hasBottom {
		g.bottomH = c.sideHeight("bottom", ch)
	}
	if g.hasTop && g.hasBottom && g.topH+g.bottomH+7 > ch {
		half := max((ch-7)/2, 3)
		if g.topH > half {
			g.topH = half
		}
		if g.bottomH > half {
			g.bottomH = half
		}
	}
	g.edX = g.midX
	g.edW = g.midW
	g.edY = 0
	g.edH = ch
	if g.hasTop {
		g.edY += g.topH + 1
		g.edH = max(g.edH-g.topH-1, 1)
	}
	if g.hasBottom {
		g.edH = max(g.edH-g.bottomH-1, 1)
	}
	return g
}

func (c *Core) editorArea() (int, int, int, int) {
	g := c.dockGeometry()
	return g.edX, g.edY, g.edW, g.edH
}

func (c *Core) terminalRect(index int) (int, int, int, int) {
	target := c.terminals[index]
	side := c.panelSide(target)
	pos, count, groupPos := 0, 0, -1
	for i, panel := range c.terminals {
		if c.panelSide(panel) != side {
			continue
		}
		if panel.tabbed && isAgentPanel(panel) {
			if groupPos < 0 {
				groupPos = count
				count++
			}
			if target.tabbed && isAgentPanel(target) {
				pos = groupPos
			}
			continue
		}
		if i == index {
			pos = count
		}
		count++
	}
	if count == 0 {
		return 0, 0, 1, 1
	}
	g := c.dockGeometry()
	switch side {
	case "left":
		y := pos * c.h / count
		next := (pos + 1) * c.h / count
		return g.stripW, y, g.leftW, max(next-y, 1)
	case "right":
		y := pos * c.h / count
		next := (pos + 1) * c.h / count
		return c.w - g.rightW, y, g.rightW, max(next-y, 1)
	case "top":
		x := g.midX + pos*g.midW/count
		next := g.midX + (pos+1)*g.midW/count
		return x, 0, max(next-x, 1), g.topH
	default:
		x := g.midX + pos*g.midW/count
		next := g.midX + (pos+1)*g.midW/count
		return x, c.h - g.bottomH, max(next-x, 1), g.bottomH
	}
}

// TerminalSizes returns the current size of every visible PTY. A full-screen
// panel is the only visible one while it is expanded.
func (c *Core) TerminalSizes() []TerminalPanelSize {
	if index := c.fullTerminalIndex(); index >= 0 {
		panel := &c.terminals[index]
		if panel.kind != panelTerminal {
			return nil
		}
		return []TerminalPanelSize{{ID: panel.id, Width: max(c.w, 1), Height: max(c.h-1-c.agentTabRows(panel), 1)}}
	}
	out := make([]TerminalPanelSize, 0, len(c.terminals))
	for i, panel := range c.terminals {
		if panel.kind != panelTerminal || !c.panelVisible(i) {
			continue
		}
		_, _, w, h := c.terminalRect(i)
		out = append(out, TerminalPanelSize{ID: panel.id, Width: max(w, 1), Height: max(h-1-c.agentTabRows(&c.terminals[i]), 1)})
	}
	return out
}

// TerminalSize is the PTY size of the focused panel.
func (c *Core) TerminalSize() (int, int) {
	if index := c.fullTerminalIndex(); index >= 0 {
		return max(c.w, 1), max(c.h-1-c.agentTabRows(&c.terminals[index]), 1)
	}
	for i, panel := range c.terminals {
		if panel.id == c.terminal.id {
			_, _, w, h := c.terminalRect(i)
			return max(w, 1), max(h-1-c.agentTabRows(&c.terminals[i]), 1)
		}
	}
	return 80, 24
}

// SetTerminalDirection moves agent PTY panels to direction and makes it the
// default side for new agent PTYs.
func (c *Core) SetTerminalDirection(direction string) error {
	switch direction {
	case "left", "right", "top", "bottom":
		if c.terminalDirection != direction {
			c.terminalDirection = direction
			c.terminalLayoutDirty = true
		}
		c.tileSides[panelTerminal] = direction
		for i := range c.terminals {
			if c.terminals[i].kind == panelTerminal && c.terminals[i].side != direction {
				c.terminals[i].side = direction
				c.terminalLayoutDirty = true
			}
		}
		if c.terminal.id != "" && c.terminal.kind == panelTerminal {
			c.terminal.side = direction
		}
		return nil
	}
	return fmt.Errorf("agent tile must be left, right, top or bottom")
}

// setPanelKindSide sets the dock side for one tool window kind and moves any
// currently open tiles of that kind.
func (c *Core) setPanelKindSide(kind panelKind, direction string) error {
	switch direction {
	case "left", "right", "top", "bottom":
		c.tileSides[kind] = direction
		if kind == panelTerminal {
			c.terminalDirection = direction
		}
		for i := range c.terminals {
			if c.terminals[i].kind == kind && c.terminals[i].side != direction {
				c.terminals[i].side = direction
				c.terminalLayoutDirty = true
			}
		}
		if c.terminal.id != "" && c.terminal.kind == kind {
			c.terminal.side = direction
		}
		return nil
	}
	return fmt.Errorf("tile side must be left, right, top or bottom")
}

// ResizeTerminal changes the width or height of the active dock side by delta
// cells.
func (c *Core) ResizeTerminal(delta int) {
	side := terminalDirectionName(c.terminalDirection)
	if c.terminal.id != "" {
		side = c.panelSide(c.terminal)
	}
	idx := dockIndex(side)
	extent := c.tileExtents[idx]
	if extent == 0 {
		if side == "left" || side == "right" {
			extent = c.sideWidth(side, max(c.w-c.toolStripWidth(), 1))
		} else {
			extent = c.sideHeight(side, max(c.h, 1))
		}
	}
	c.tileExtents[idx] = max(extent+delta, 3)
	if side == c.terminalDirection {
		c.terminalExtent = c.tileExtents[idx]
	}
	c.terminalLayoutDirty = true
}

// TerminalKey handles session-wide keys while a tile is focused. It returns
// false when the key should be written to a PTY.
func (c *Core) TerminalKey(key string) bool {
	if c.pasting {
		if r := pasteRune(key); r != 0 {
			c.paste = append(c.paste, r)
		}
		return true
	}
	if c.inCmd {
		c.msg = ""
		c.cmdKey(key)
		return true
	}
	if c.palette.kind != 0 {
		c.paletteKey(key)
		return true
	}
	if key == "<F10>" {
		c.FocusEditor()
		return true
	}
	// Shift-PgUp/PgDn is the terminal scrollback; components scroll their own.
	if c.terminal.kind == panelTerminal && (key == "<S-PgUp>" || key == "<S-PgDn>") {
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
		case "x", "X", "ч", "Ч":
			c.closePanel(c.terminal.id)
		default:
			return false
		}
		return true
	}
	if key == "<C-q>" {
		c.detachPrefix = true
		return true
	}
	if c.terminal.kind != panelTerminal {
		c.componentKey(key)
		return true
	}
	if key == "<C-c>" {
		if idx := c.terminalIndex(c.terminal.id); idx >= 0 && c.terminals[idx].sel.active {
			c.copyTerminalSelection(&c.terminals[idx])
			return true
		}
	}
	return false
}

// closePanel stops an agent (PTY or ACP) or hides a component, matching the
// tile's kind.
func (c *Core) closePanel(id string) {
	if index := c.terminalIndex(id); index >= 0 {
		switch c.terminals[index].kind {
		case panelTerminal:
			c.agentReq = &AgentRequest{Action: AgentClose, ID: id}
			return
		case panelChat:
			if c.chat.id == id && c.chat.closed {
				c.CloseTerminal(id)
				return
			}
			c.agentReq = &AgentRequest{Action: AgentClose, ID: id}
			return
		default:
			c.collapseTerminal(id)
			return
		}
	}
	c.agentReq = &AgentRequest{Action: AgentClose, ID: id}
}

// reopenCollapsed restores a panel from the collapsed bar. Components reopen
// in core; agents ask the server to show their PTY screen again.
func (c *Core) reopenCollapsed(id string) {
	switch id {
	case projectPanelID:
		c.showProjectPanel()
	case debugPanelID:
		c.showDebugPanel(true)
	case gitPanelID:
		if c.git.view.kind != gitViewNone {
			c.showGitPanel(true)
		}
	case problemsPanelID:
		c.showProblemsPanel()
	case commitPanelID:
		if c.git.commit.active {
			c.showCommitPanel(true)
		}
	case testPanelID:
		c.showTestPanel(true)
	case dbPanelID:
		c.showDBPanel(true)
	default:
		c.agentReq = &AgentRequest{Action: AgentShow, ID: id}
	}
}

// tileCommand handles :tile — dock a component, move the dock side, close or
// list tiles. :agent tile stays an alias for changing the side.
func (c *Core) tileCommand(arg string) {
	f := strings.Fields(arg)
	if len(f) == 0 {
		c.fail("usage: :tile project [left|right|top|bottom] · close <id> · list")
		return
	}
	switch f[0] {
	case "close":
		if len(f) != 2 {
			c.fail("usage: :tile close <id>")
			return
		}
		c.closePanel(f[1])
		return
	case "list":
		c.info(c.tileSummary())
		return
	}
	if len(f) == 1 {
		switch f[0] {
		case "left", "right", "top", "bottom":
			if err := c.SetTerminalDirection(f[0]); err != nil {
				c.fail(err.Error())
			}
			return
		}
	}
	direction := ""
	if len(f) == 2 {
		switch f[1] {
		case "left", "right", "top", "bottom":
			direction = f[1]
		default:
			c.fail("usage: :tile <component> [left|right|top|bottom]")
			return
		}
	} else if len(f) > 2 {
		c.fail("usage: :tile <component> [left|right|top|bottom]")
		return
	}
	switch f[0] {
	case "project", "tree":
		if direction != "" {
			if err := c.setPanelKindSide(panelProject, direction); err != nil {
				c.fail(err.Error())
				return
			}
		}
		if c.projectOpen() {
			c.FocusTerminal(projectPanelID)
			return
		}
		c.showProjectPanel()
	case "debug":
		if direction != "" {
			if err := c.setPanelKindSide(panelDebug, direction); err != nil {
				c.fail(err.Error())
				return
			}
		}
		if c.debugOpen() {
			c.FocusTerminal(debugPanelID)
			return
		}
		c.showDebugPanel(true)
	case "git":
		if direction != "" {
			if err := c.setPanelKindSide(panelGit, direction); err != nil {
				c.fail(err.Error())
				return
			}
		}
		if c.gitOpen() {
			c.FocusTerminal(gitPanelID)
			return
		}
		c.openGitLog("")
	case "chat":
		if direction != "" {
			if err := c.setPanelKindSide(panelChat, direction); err != nil {
				c.fail(err.Error())
				return
			}
		}
		if c.chat.id == "" {
			c.fail("no agent chat: start one with :agent acp -- <command> or :agent rpc pi")
			return
		}
		if c.terminalIndex(c.chat.id) >= 0 {
			c.FocusTerminal(c.chat.id)
			return
		}
		c.agentReq = &AgentRequest{Action: AgentShow, ID: c.chat.id}
	case "problems", "diagnostics":
		if direction != "" {
			if err := c.setPanelKindSide(panelProblems, direction); err != nil {
				c.fail(err.Error())
				return
			}
		}
		if c.problemsOpen() {
			c.FocusTerminal(problemsPanelID)
			return
		}
		c.openProblems()
	case "commit":
		if direction != "" {
			if err := c.setPanelKindSide(panelCommit, direction); err != nil {
				c.fail(err.Error())
				return
			}
		}
		if c.commitOpen() {
			c.FocusTerminal(commitPanelID)
			return
		}
		c.openCommit("")
	case "test", "tests":
		if direction != "" {
			if err := c.setPanelKindSide(panelTest, direction); err != nil {
				c.fail(err.Error())
				return
			}
		}
		if c.testOpen() {
			c.FocusTerminal(testPanelID)
			return
		}
		c.showTestPanel(true)
	case "db", "database":
		if direction != "" {
			if err := c.setPanelKindSide(panelDB, direction); err != nil {
				c.fail(err.Error())
				return
			}
		}
		if c.dbOpen() {
			c.FocusTerminal(dbPanelID)
			return
		}
		c.dbOpenTile()
	default:
		c.fail("unknown tile " + f[0] + ": try project, debug, git, chat, problems, commit, test or db")
	}
}

func (c *Core) tileSummary() string {
	if len(c.terminals) == 0 {
		return "no tiles"
	}
	var b strings.Builder
	b.WriteString("tiles: ")
	for i, panel := range c.terminals {
		if i > 0 {
			b.WriteString(" · ")
		}
		b.WriteString(panel.title)
	}
	return b.String()
}

// componentKey forwards a key to the focused IDE component.
func (c *Core) componentKey(key string) {
	switch c.terminal.kind {
	case panelProject:
		c.projectKey(key)
	case panelDebug:
		c.debugKey(key)
	case panelGit:
		c.gitTileKey(key)
	case panelChat:
		c.chatKey(key)
	case panelProblems:
		c.problemsKey(key)
	case panelCommit:
		c.commitKey(key)
	case panelTest:
		c.testKey(key)
	case panelDB:
		c.dbTileKey(key)
	}
}

// componentMouse forwards a mouse event inside a component tile.
func (c *Core) componentMouse(panel *terminalState, x, y, w, h int, m Mouse) {
	switch panel.kind {
	case panelProject:
		c.projectTileMouse(panel, x, y, w, h, m)
	case panelDebug:
		c.debugTileMouse(panel, x, y, w, h, m)
	case panelGit:
		c.gitTileMouse(panel, x, y, w, h, m)
	case panelChat:
		c.chatTileMouse(panel, x, y, w, h, m)
	case panelProblems:
		c.problemsTileMouse(panel, x, y, w, h, m)
	case panelCommit:
		c.commitTileMouse(panel, x, y, w, h, m)
	case panelTest:
		c.testTileMouse(panel, x, y, w, h, m)
	case panelDB:
		c.dbTileMouse(panel, x, y, w, h, m)
	}
}

func (c *Core) renderTerminalPanel(g *ui.Grid, panel *terminalState, x, y, w, h int, focused bool) ui.Cursor {
	previousChat := c.chat
	swapChat := panel.kind == panelChat && panel.id != c.chat.id
	if swapChat {
		if saved, ok := c.chatSnapshots[panel.id]; ok {
			c.chat = saved
		} else {
			c.chat = chatState{id: panel.id, title: panel.title}
		}
	}
	g.Fill(x, y, w, h, ' ', c.theme.Text)
	tabRows := c.agentTabRows(panel)
	c.renderAgentTabs(g, panel, x, y, w)
	contentY := y + tabRows
	rows := max(h-1-tabRows, 0)
	cur := ui.Cursor{Shape: ui.CursorHidden}
	switch panel.kind {
	case panelProject:
		c.renderProjectTile(g, x, contentY, w, rows, focused)
	case panelDebug:
		c.renderDebugTile(g, x, contentY, w, rows, focused)
	case panelGit:
		cur = c.renderGitTile(g, x, contentY, w, rows, focused)
	case panelChat:
		cur = c.renderChatTile(g, x, contentY, w, rows, focused)
	case panelProblems:
		c.renderProblemsTile(g, x, contentY, w, rows, focused)
	case panelCommit:
		cur = c.renderCommitTile(g, x, contentY, w, rows, focused)
	case panelTest:
		c.renderTestTile(g, x, contentY, w, rows, focused)
	case panelDB:
		cur = c.renderDBTile(g, x, contentY, w, rows, focused)
	default:
		f := &panel.frame
		for row := 0; row < min(rows, f.Height); row++ {
			for col := 0; col < min(w, f.Width); col++ {
				cell := f.Cells[row*f.Width+col]
				st := cell.Style
				if panel.sel.contains(row, col) {
					st.Bg = c.theme.Selection.Bg
				}
				g.Set(x+col, contentY+row, cell.Ch, st)
			}
		}
	}
	statusY := y + h - 1
	statusStyle := c.theme.Status
	if focused {
		statusStyle = c.theme.ModeNormal
	}
	g.Fill(x, statusY, w, 1, ' ', statusStyle)
	var statusEnd int
	switch panel.kind {
	case panelDebug:
		statusEnd = g.Text(x, statusY, x+w, c.debugStatusLine(), statusStyle)
	case panelGit:
		statusEnd = g.Text(x, statusY, x+w, c.gitTileStatusLine(), statusStyle)
	case panelChat:
		statusEnd = g.Text(x, statusY, x+w, panel.title, statusStyle)
		statusEnd = g.Text(statusEnd, statusY, x+w, " · ", statusStyle)
		statusEnd = g.Text(statusEnd, statusY, x+w, c.chatStatusLine(), statusStyle)
		if modeLabel := c.chatVimModeLabel(); modeLabel != "" {
			statusEnd = g.Text(statusEnd, statusY, x+w, modeLabel, statusStyle)
		}
	case panelTest:
		statusEnd = g.Text(x, statusY, x+w, c.testStatusLine(), statusStyle)
	case panelDB:
		statusEnd = g.Text(x, statusY, x+w, c.dbStatusLine(), statusStyle)
	default:
		statusEnd = g.Text(x, statusY, x+w, panel.status, statusStyle)
	}
	if panel.scrolled {
		statusEnd = g.Text(x, statusY, x+w, " SCROLLBACK ", statusStyle)
		statusEnd = g.Text(statusEnd, statusY, x+w, panel.title, statusStyle)
	}
	// Close button in the last status cell.
	g.Set(x+w-1, statusY, '×', c.theme.Error)
	c.renderPanelHints(g, panel, x, statusY, w, statusEnd, focused, statusStyle)
	f := &panel.frame
	if panel.kind == panelTerminal && focused && !panel.scrolled && f.CursorVisible && f.CursorX >= 0 && f.CursorX < w && f.CursorY >= 0 && f.CursorY < rows {
		cur = ui.Cursor{X: x + f.CursorX, Y: contentY + f.CursorY, Shape: ui.CursorBar}
	}
	if swapChat {
		c.chatSnapshots[panel.id] = c.chat
		c.chat = previousChat
	}
	return cur
}

type panelHintAction uint8

const (
	panelHintFocusEditor panelHintAction = iota + 1
	panelHintHide
	panelHintClose
	panelHintToggleFull
	panelHintLive
	panelHintTestRerun
	panelHintTestCopy
	panelHintTestStop
	panelHintChatVim
)

type panelHintItem struct {
	label  string
	action panelHintAction
}

type panelHintHit struct {
	panelID string
	x, y, w int
	action  panelHintAction
}

var (
	panelHintsDocked = []panelHintItem{
		{label: "F10 editor", action: panelHintFocusEditor},
		{label: "Ctrl-q a hide", action: panelHintHide},
		{label: "x close", action: panelHintClose},
		{label: "f full", action: panelHintToggleFull},
	}
	panelHintsFull = []panelHintItem{
		{label: "F10 editor", action: panelHintFocusEditor},
		{label: "Ctrl-q f tile", action: panelHintToggleFull},
	}
	panelHintsScrolled = []panelHintItem{
		{label: "Shift-PgDn live", action: panelHintLive},
		{label: "F10 editor", action: panelHintFocusEditor},
	}
	panelHintsTestIdle = []panelHintItem{
		{label: "r rerun", action: panelHintTestRerun},
		{label: "c copy", action: panelHintTestCopy},
	}
	panelHintsTestRunning = []panelHintItem{
		{label: "s stop", action: panelHintTestStop},
		{label: "c copy", action: panelHintTestCopy},
	}
	panelHintsChatVimOff = []panelHintItem{
		{label: "Ctrl-g vim", action: panelHintChatVim},
	}
	panelHintsChatVimOn = []panelHintItem{
		{label: "Esc exit vim", action: panelHintChatVim},
	}
)

func hintGroupWidth(items []panelHintItem) int {
	if len(items) == 0 {
		return 0
	}
	w := 0
	for i, it := range items {
		if i > 0 {
			w += 3 // " · "
		}
		w += ui.TextWidth(it.label)
	}
	return w
}

// renderPanelHints draws clickable hints on the right side of a panel's status
// bar. It runs on the render path and must not allocate in steady state.
func (c *Core) renderPanelHints(g *ui.Grid, panel *terminalState, x, y, w, statusEnd int, focused bool, st ui.Style) {
	var extra, primary []panelHintItem
	if panel.kind == panelTest && c.test.hasCurrent {
		if c.test.running {
			extra = panelHintsTestRunning
		} else {
			extra = panelHintsTestIdle
		}
	} else if panel.kind == panelChat && !c.chat.closed {
		if c.chat.vim.active {
			extra = panelHintsChatVimOn
		} else {
			extra = panelHintsChatVimOff
		}
	}
	if focused {
		switch {
		case panel.scrolled:
			primary = panelHintsScrolled
		case c.terminalFull:
			primary = panelHintsFull
		default:
			primary = panelHintsDocked
		}
	}
	avail := w - 1 - (statusEnd - x) - 1
	if avail <= 1 {
		return
	}
	extraW := hintGroupWidth(extra)
	primaryW := hintGroupWidth(primary)
	var useExtra, usePrimary bool
	totalW := 0
	switch {
	case extraW > 0 && primaryW > 0 && extraW+3+primaryW+1 <= avail:
		useExtra, usePrimary = true, true
		totalW = extraW + 3 + primaryW + 1
	case primaryW > 0 && primaryW+1 <= avail:
		usePrimary = true
		totalW = primaryW + 1
	case extraW > 0 && extraW+1 <= avail:
		useExtra = true
		totalW = extraW + 1
	default:
		return
	}
	limit := x + w - 1
	cx := limit - totalW
	drawn := false
	drawGroup := func(items []panelHintItem) {
		for _, it := range items {
			if drawn {
				cx = g.Text(cx, y, limit, " · ", st)
			}
			start := cx
			cx = g.Text(cx, y, limit, it.label, st)
			if cx > start {
				c.panelHints = append(c.panelHints, panelHintHit{
					panelID: panel.id, x: start, y: y, w: cx - start, action: it.action,
				})
			}
			drawn = true
		}
	}
	if useExtra {
		drawGroup(extra)
	}
	if usePrimary {
		drawGroup(primary)
	}
}

func (c *Core) triggerPanelHint(panelID string, x, y int) bool {
	for _, h := range c.panelHints {
		if h.panelID != panelID || y != h.y || x < h.x || x >= h.x+h.w {
			continue
		}
		switch h.action {
		case panelHintFocusEditor:
			c.FocusEditor()
		case panelHintHide:
			c.collapseTerminal(panelID)
		case panelHintClose:
			c.closePanel(panelID)
		case panelHintToggleFull:
			c.FocusTerminal(panelID)
			if !c.ToggleTerminalFull() {
				c.fail("no visible agent panels")
			}
		case panelHintLive:
			c.scrollTerminalLive(panelID)
		case panelHintTestRerun:
			if c.test.hasCurrent {
				c.runTestCaseForPath(c.test.current, c.test.currentPath)
			}
		case panelHintTestCopy:
			if c.test.hasCurrent {
				c.copyToClipboard(c.test.current.Shell)
			}
		case panelHintTestStop:
			c.stopTest()
		case panelHintChatVim:
			c.FocusTerminal(panelID)
			c.toggleChatVim()
		}
		return true
	}
	return false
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
			// Ctrl+right-click collapses the tile, the process keeps running.
			if m.Action == Context && m.Ctrl {
				c.collapseTerminal(panel.id)
				return true
			}
			tabRows := c.agentTabRows(panel)
			if tabRows > 0 && m.Y == 0 {
				if id, ok := c.agentTabAt(m.X, m.Y); ok {
					if m.Action == Context {
						c.openAgentMenu(m.X, m.Y, id)
					} else if m.Action == Press {
						c.FocusTerminal(id)
					}
				}
				return true
			}
			// The bottom row is the status bar: close button and clickable hints.
			if m.Y == c.h-1 {
				if m.Action == Context && isAgentPanel(*panel) {
					c.openAgentMenu(m.X, m.Y, panel.id)
				} else if m.Action == Press {
					if m.X == c.w-1 {
						c.closePanel(panel.id)
					} else {
						c.triggerPanelHint(panel.id, m.X, m.Y)
					}
				}
				return true
			}
			if panel.kind != panelTerminal {
				if panel.kind == panelChat && panel.id != c.chat.id {
					if m.Action == Press || m.Action == Context {
						c.FocusTerminal(panel.id)
					}
					return true
				}
				c.componentMouse(panel, 0, tabRows, c.w, c.h-tabRows, m)
				return true
			}
			c.handleTerminalPanelMouse(panel, m.X, m.Y-tabRows, m)
			return true
		}
	}
	// Continue an active PTY drag even if the pointer leaves the panel bounds.
	if m.Action == Drag || m.Action == Release {
		for i := range c.terminals {
			if c.panelVisible(i) && c.terminals[i].kind == panelTerminal && c.terminals[i].sel.dragging {
				x, y, _, _ := c.terminalRect(i)
				c.handleTerminalPanelMouse(&c.terminals[i], m.X-x, m.Y-y-c.agentTabRows(&c.terminals[i]), m)
				return true
			}
		}
	}
	geo := c.dockGeometry()
	if c.resizingSide != "" {
		if m.Action == Release {
			c.resizingSide = ""
			return true
		}
		if m.Action == Drag {
			idx := dockIndex(c.resizingSide)
			switch c.resizingSide {
			case "left":
				c.tileExtents[idx] = max(m.X-geo.stripW, 3)
			case "right":
				c.tileExtents[idx] = max(c.w-m.X, 3)
			case "top":
				c.tileExtents[idx] = max(m.Y, 3)
			case "bottom":
				c.tileExtents[idx] = max(c.h-m.Y, 3)
			}
			if c.resizingSide == c.terminalDirection {
				c.terminalExtent = c.tileExtents[idx]
			}
			c.terminalLayoutDirty = true
			return true
		}
	}
	if m.Action == Press {
		switch {
		case geo.hasLeft && m.X == geo.stripW+geo.leftW:
			c.resizingSide = "left"
			return true
		case geo.hasRight && m.X == c.w-geo.rightW-1:
			c.resizingSide = "right"
			return true
		case geo.hasTop && m.Y == geo.topH && m.X >= geo.midX && m.X < geo.midX+geo.midW:
			c.resizingSide = "top"
			return true
		case geo.hasBottom && m.Y == c.h-geo.bottomH-1 && m.X >= geo.midX && m.X < geo.midX+geo.midW:
			c.resizingSide = "bottom"
			return true
		}
	}
	for i := range c.terminals {
		if !c.panelVisible(i) {
			continue
		}
		panel := &c.terminals[i]
		x, y, w, h := c.terminalRect(i)
		if m.X >= x && m.X < x+w && m.Y >= y && m.Y < y+h {
			// Ctrl+right-click collapses the tile, the process keeps running.
			if m.Action == Context && m.Ctrl {
				c.collapseTerminal(panel.id)
				return true
			}
			tabRows := c.agentTabRows(panel)
			if tabRows > 0 && m.Y == y {
				if id, ok := c.agentTabAt(m.X, m.Y); ok {
					if m.Action == Context {
						c.openAgentMenu(m.X, m.Y, id)
					} else if m.Action == Press {
						c.FocusTerminal(id)
					}
				}
				return true
			}
			// The bottom row is the status bar: close button and clickable hints;
			// clicking empty status space focuses the panel.
			if m.Y == y+h-1 {
				if m.Action == Context && isAgentPanel(*panel) {
					c.openAgentMenu(m.X, m.Y, panel.id)
				} else if m.Action == Press {
					if m.X == x+w-1 {
						c.closePanel(panel.id)
					} else if !c.triggerPanelHint(panel.id, m.X, m.Y) {
						c.FocusTerminal(panel.id)
					}
				}
				return true
			}
			if panel.kind != panelTerminal {
				if panel.kind == panelChat && panel.id != c.chat.id {
					if m.Action == Press || m.Action == Context {
						c.FocusTerminal(panel.id)
					}
					return true
				}
				c.componentMouse(panel, x, y+tabRows, w, h-tabRows, m)
				return true
			}
			if m.Action == Press || m.Action == Context {
				c.FocusTerminal(panel.id)
			}
			if m.Action == WheelUp || m.Action == WheelDown {
				c.FocusTerminal(panel.id)
			}
			c.handleTerminalPanelMouse(panel, m.X-x, m.Y-y-tabRows, m)
			return true
		}
	}
	return false
}

func (c *Core) terminalClampPos(panel *terminalState, localX, localY int) (terminalPos, bool) {
	f := panel.frame
	if f.Width <= 0 || f.Height <= 0 {
		return terminalPos{}, false
	}
	return terminalPos{
		row: min(max(localY, 0), f.Height-1),
		col: min(max(localX, 0), f.Width-1),
	}, true
}

func (c *Core) handleTerminalPanelMouse(panel *terminalState, localX, localY int, m Mouse) {
	switch m.Action {
	case Context:
		if panel.sel.active {
			c.copyTerminalSelection(panel)
		}
		return
	case WheelUp, WheelDown:
		if !m.Shift && c.forwardTerminalMouse(panel, localX, localY, m.Action) {
			return
		}
		delta := wheelStep
		if m.Action == WheelUp {
			delta = -delta
		}
		c.scrollTerminal(panel.id, delta)
		return
	case Press:
		panel.sel = terminalSelection{}
		forwarded := !m.Shift && c.forwardTerminalMouse(panel, localX, localY, m.Action)
		// Start local selection when mouse reporting is off, Shift is held,
		// or the app only tracks clicks without motion.
		if !forwarded || !panel.frame.MouseMotion {
			if pos, ok := c.terminalClampPos(panel, localX, localY); ok {
				panel.sel = terminalSelection{start: pos, end: pos, dragging: true}
			}
		}
	case Drag:
		if panel.sel.dragging {
			if pos, ok := c.terminalClampPos(panel, localX, localY); ok {
				panel.sel.end = pos
				panel.sel.active = panel.sel.start != pos
			}
			return
		}
		if !m.Shift {
			c.forwardTerminalMouse(panel, localX, localY, m.Action)
		}
	case Release:
		if panel.sel.dragging {
			if pos, ok := c.terminalClampPos(panel, localX, localY); ok {
				panel.sel.end = pos
				panel.sel.active = panel.sel.start != pos
			}
			panel.sel.dragging = false
			if !m.Shift && !panel.sel.active {
				c.forwardTerminalMouse(panel, localX, localY, m.Action)
			}
			return
		}
		if !m.Shift {
			c.forwardTerminalMouse(panel, localX, localY, m.Action)
		}
	}
}

func selectedTerminalText(panel *terminalState) string {
	if !panel.sel.active {
		return ""
	}
	f := panel.frame
	if f.Width <= 0 || f.Height <= 0 || len(f.Cells) < f.Width*f.Height {
		return ""
	}
	a, b := panel.sel.start, panel.sel.end
	if terminalPosLess(b, a) {
		a, b = b, a
	}
	a.row = min(max(a.row, 0), f.Height-1)
	b.row = min(max(b.row, 0), f.Height-1)
	a.col = min(max(a.col, 0), f.Width-1)
	b.col = min(max(b.col, 0), f.Width-1)

	var out strings.Builder
	var rowBuf strings.Builder
	for row := a.row; row <= b.row; row++ {
		if row > a.row {
			out.WriteByte('\n')
		}
		c0, c1 := 0, f.Width-1
		if row == a.row {
			c0 = a.col
		}
		if row == b.row {
			c1 = b.col
		}
		rowBuf.Reset()
		for col := c0; col <= c1; col++ {
			ch := f.Cells[row*f.Width+col].Ch
			if ch == 0 {
				continue
			}
			rowBuf.WriteRune(ch)
		}
		out.WriteString(strings.TrimRight(rowBuf.String(), " "))
	}
	return out.String()
}

func (c *Core) copyTerminalSelection(panel *terminalState) {
	text := selectedTerminalText(panel)
	panel.sel = terminalSelection{}
	if c.terminal.id == panel.id {
		c.terminal.sel = terminalSelection{}
	}
	if text == "" {
		return
	}
	c.copyToClipboard(text)
	c.info("terminal selection copied")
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
