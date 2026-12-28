package core

// Space 1..9 toggles docked tool windows, IDEA-style. The mapping is fixed
// and documented in :help; slot 2 (Structure) has no panel yet and reports
// that instead of doing anything. Every slot follows the same rule: hidden
// opens and focuses, visible but unfocused focuses, focused collapses — the
// same open/focus/collapse helpers the tool strip and :tile use.

// toggleTileShortcut handles one digit after the leader.
func (c *Core) toggleTileShortcut(digit string) {
	switch digit {
	case "1":
		c.toggleProject()
	case "2":
		c.info("structure: not implemented yet")
	case "3":
		c.toggleTileByID(problemsPanelID, c.openProblems)
	case "4":
		c.toggleTileByID(gitPanelID, func() { c.openGitLog("") })
	case "5":
		c.toggleTileByID(commitPanelID, func() { c.openCommit("") })
	case "6":
		c.toggleDebugPanel()
	case "7":
		c.toggleTileByID(testPanelID, func() { c.showTestPanel(true) })
	case "8":
		c.toggleTileByID(dbPanelID, c.dbOpenTile)
	case "9":
		c.toggleAgentTile()
	}
}

// toggleTileByID applies the shared hidden/focused rule for a tile with a
// fixed id, calling open when the tile is not visible.
func (c *Core) toggleTileByID(id string, open func()) {
	switch {
	case c.terminalIndex(id) < 0:
		open()
	case c.terminal.id == id:
		c.collapseTerminal(id)
	default:
		c.FocusTerminal(id)
	}
}

// toggleAgentTile toggles the focused agent panel (PTY or ACP chat). With no
// visible agent it reopens the last chat, if one was started this session.
func (c *Core) toggleAgentTile() {
	if index := c.terminalIndex(c.terminal.id); index >= 0 && isAgentPanel(c.terminals[index]) {
		c.collapseTerminal(c.terminals[index].id)
		return
	}
	for _, panel := range c.terminals {
		if isAgentPanel(panel) {
			c.FocusTerminal(panel.id)
			return
		}
	}
	if c.chat.id != "" {
		c.agentReq = &AgentRequest{Action: AgentShow, ID: c.chat.id}
		return
	}
	c.fail("no agent: start one with :agent run -- <command> or :agent acp -- <command>")
}
