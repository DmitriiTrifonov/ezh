package core

// tileSlotKey implements the IntelliJ-style Space 1..9 tool-window shortcuts
// from the leader key: a hidden tile opens and focuses, a visible but
// unfocused tile focuses, a focused tile collapses to its chip. Slot 2
// (Structure) has no tool window yet and says so gracefully.
func (c *Core) tileSlotKey(key string) {
	switch key {
	case "1":
		c.toggleProject()
	case "2":
		c.info("slot 2: no Structure tool window yet")
	case "3":
		c.toggleDock(problemsPanelID, c.openProblems)
	case "4":
		c.toggleDock(gitPanelID, func() { c.openGitLog("") })
	case "5":
		c.toggleDock(commitPanelID, func() { c.openCommit("") })
	case "6":
		c.toggleDebugPanel()
	case "7":
		c.toggleDock(testPanelID, func() { c.showTestPanel(true) })
	case "8":
		c.toggleDock(dbPanelID, c.dbOpenTile)
	case "9":
		c.toggleChatDock()
	}
}

// toggleChatDock focuses or collapses the ACP chat tile; without a chat it
// asks for one gracefully.
func (c *Core) toggleChatDock() {
	if c.chat.id == "" {
		c.fail("no agent chat: start one with :agent acp -- <command> or :agent rpc pi")
		return
	}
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
	c.fail("chat closed: start a new one with :agent acp -- <command>")
}

// toggleDock focuses a docked tool window by id: a hidden tile opens via
// open, a visible but unfocused tile focuses, a focused tile collapses.
func (c *Core) toggleDock(id string, open func()) {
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

// isTileSlotDigit reports whether key is a Space 1..9 tool-window slot.
func isTileSlotDigit(key string) bool {
	return len(key) == 1 && key[0] >= '1' && key[0] <= '9'
}

// componentLeaderKey lets the Space 1..9 shortcuts work while a component
// tile is focused. Space only arms the leader for tiles that do not use it
// as text (the chat and commit tiles type spaces, the debug tile collapses
// on Space, and the database tile edits a query); digits otherwise keep
// their in-tile meaning (the git tile uses 1/2 for the log and branches
// tabs).
func (c *Core) componentLeaderKey(k string) bool {
	switch c.terminal.kind {
	case panelProject, panelProblems, panelGit, panelTest:
	case panelDB:
		if c.db.editing {
			return false
		}
	default:
		return false
	}
	if k == " " || k == "<Space>" {
		c.leader = true
		return true
	}
	if c.leader {
		c.leader = false
		c.leaderKey(k)
		return true
	}
	return false
}
