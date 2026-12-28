package core

// Tool window quick shortcuts: Space 1..9 toggles and focuses the docked tool
// windows in the spirit of IDEA (docs/ARCHITECTURE.md, section 7). A hidden
// window opens and focuses, a visible but unfocused one focuses, and the
// focused one hides. The same digits work from the editor leader and from a
// focused component tile that does not use Space for its own input.

// tileLeaderHint is the status message shown when Space arms the leader.
const tileLeaderHint = "tool windows: Space 1 project · 3 problems · 4 git · 5 commit · 6 debug · 7 tests · 8 db · 9 agent"

// tileSlotDigit maps a key to its Space <n> tool window slot (1..9), or
// ok=false for any other key.
func tileSlotDigit(key string) (int, bool) {
	if len(key) == 1 && key[0] >= '1' && key[0] <= '9' {
		return int(key[0] - '0'), true
	}
	return 0, false
}

// toggleTileSlot toggles the tool window of slot n (1..9). Slot 2 is reserved
// for the Structure tile, which does not exist yet, and reports that.
func (c *Core) toggleTileSlot(n int) {
	switch n {
	case 1:
		c.toggleTilePanel(projectPanelID, c.showProjectPanel)
	case 2:
		c.info("structure tile: not implemented yet")
	case 3:
		c.toggleTilePanel(problemsPanelID, c.openProblems)
	case 4:
		c.toggleTilePanel(gitPanelID, func() { c.openGitLog("") })
	case 5:
		c.toggleTilePanel(commitPanelID, func() { c.openCommit("") })
	case 6:
		c.toggleTilePanel(debugPanelID, func() { c.showDebugPanel(true) })
	case 7:
		c.toggleTilePanel(testPanelID, func() { c.showTestPanel(true) })
	case 8:
		c.toggleTilePanel(dbPanelID, c.dbOpenTile)
	case 9:
		c.toggleAgentTile()
	}
}

// toggleTilePanel applies the IDEA toggle to one component tile: hidden
// opens and focuses it, collapsed reopens it from the status bar, visible but
// unfocused focuses it, and focused hides it. open docks the tile when it was
// never shown; components with preconditions (git, commit) report them.
func (c *Core) toggleTilePanel(id string, open func()) {
	if c.terminalIndex(id) >= 0 {
		if c.terminal.id == id {
			c.collapseTerminal(id)
		} else {
			c.FocusTerminal(id)
		}
		return
	}
	if c.collapsedIndex(id) >= 0 {
		c.reopenCollapsed(id)
		return
	}
	open()
}

// toggleAgentTile applies the IDEA toggle to agent panels: the ACP chat
// first, then a visible PTY panel, then a collapsed agent; with no agent at
// all it asks the server to run one (like the tool strip's ✦ button).
func (c *Core) toggleAgentTile() {
	if c.chat.id != "" {
		if c.terminalIndex(c.chat.id) >= 0 {
			if c.terminal.id == c.chat.id {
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
	c.agentReq = &AgentRequest{Action: AgentRun}
}

// collapsedIndex returns the position of a hidden panel in the collapsed bar.
func (c *Core) collapsedIndex(id string) int {
	for i := range c.collapsed {
		if c.collapsed[i].id == id {
			return i
		}
	}
	return -1
}

// componentUsesSpace reports whether the focused component tile consumes
// Space for its own input (chat text, the commit checklist, the debug
// tile's collapse, SQL editing). Those tiles keep Space; the others let it
// arm the Space 1..9 tool window leader.
func (c *Core) componentUsesSpace() bool {
	switch c.terminal.kind {
	case panelChat, panelCommit, panelDebug:
		return true
	case panelDB:
		return c.db.editing
	}
	return false
}
