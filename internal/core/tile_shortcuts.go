package core

// Tool window quick shortcuts: Space 1..9 toggles the docked tool windows
// IDEA-style. The mapping (docs/tasks/15-tile-shortcuts.md):
//
//	1 project · 2 structure (not implemented yet) · 3 problems · 4 git ·
//	5 commit · 6 debug · 7 tests · 8 database · 9 chat/agents
//
// From the editor the digits follow the Space leader. A focused tool window
// consumes its keys through componentKey, so Space also arms the same digits
// inside tiles that do not use Space themselves.

// toolSlot toggles the tool window of one Space 1..9 slot: hidden opens and
// focuses it, visible-but-unfocused focuses it, focused collapses it into the
// status bar, and a collapsed tile reopens from the bar.
func (c *Core) toolSlot(digit string) {
	switch digit {
	case "1":
		c.toggleToolTile(projectPanelID, c.showProjectPanel)
	case "2":
		c.info("Space 2 (structure) is not implemented yet; Space o opens the outline")
	case "3":
		c.toggleToolTile(problemsPanelID, c.openProblems)
	case "4":
		c.toggleToolTile(gitPanelID, func() { c.openGitLog("") })
	case "5":
		c.toggleToolTile(commitPanelID, func() { c.openCommit("") })
	case "6":
		c.toggleToolTile(debugPanelID, func() { c.showDebugPanel(true) })
	case "7":
		c.toggleToolTile(testPanelID, func() { c.showTestPanel(true) })
	case "8":
		c.toggleToolTile(dbPanelID, c.dbOpenTile)
	case "9":
		c.toolSlotChat()
	}
}

func (c *Core) toggleToolTile(id string, open func()) {
	if c.terminalIndex(id) >= 0 {
		if c.terminal.id == id {
			c.collapseTerminal(id)
		} else {
			c.FocusTerminal(id)
		}
		return
	}
	if c.panelCollapsed(id) {
		c.reopenCollapsed(id)
		return
	}
	open()
}

// toolSlotChat toggles the ACP chat tile; without a chat it cycles the visible
// panels like Space i, and says so when there is nothing to show.
func (c *Core) toolSlotChat() {
	if c.chat.id != "" {
		c.toggleToolTile(c.chat.id, func() {
			c.agentReq = &AgentRequest{Action: AgentShow, ID: c.chat.id}
		})
		return
	}
	if !c.FocusNextTerminal() {
		c.info("no chat window: :agent acp -- <command> or :agent rpc pi opens one")
	}
}

func (c *Core) panelCollapsed(id string) bool {
	for i := range c.collapsed {
		if c.collapsed[i].id == id {
			return true
		}
	}
	return false
}

// toolPrefixKey implements Space <n> inside a focused tool window. Space arms
// the prefix only where the tile does not use Space itself (the commit
// checkboxes, the debug collapse and the chat/db text input keep it); the next
// digit toggles that tool window, any other key cancels the prefix. It reports
// whether the key was consumed.
func (c *Core) toolPrefixKey(key string) bool {
	if c.toolPrefix {
		c.toolPrefix = false
		if isToolSlotDigit(key) {
			c.toolSlot(key)
			return true
		}
		return false
	}
	if key != " " && key != "<Space>" {
		return false
	}
	if !c.toolSpaceAllowed() {
		return false
	}
	c.toolPrefix = true
	c.info("tool window: 1 project · 3 problems · 4 git · 5 commit · 6 debug · 7 tests · 8 db · 9 chat")
	return true
}

// toolSpaceAllowed reports whether the focused component tile leaves Space free
// for the tool-window prefix.
func (c *Core) toolSpaceAllowed() bool {
	if c.terminal.id == "" {
		return false
	}
	switch c.terminal.kind {
	case panelProject, panelProblems, panelTest:
		return true
	case panelGit:
		return !c.git.branchForm.active
	case panelDB:
		return !c.db.editing
	}
	return false
}

func isToolSlotDigit(key string) bool {
	return len(key) == 1 && key >= "1" && key <= "9"
}
