package core

// tileSlots maps Space 1..9 to tool windows, IntelliJ-style. Every slot is
// an implemented tile; there is no Structure tile, so slot 2 is Problems
// rather than a dead key. The mapping is fixed (not config-driven) to keep
// the render and help paths allocation-free.
var tileSlots = [10]struct {
	name string
	id   string // "" for the agent/terminal slot, handled via the tool strip
}{
	{}, // 0 unused
	{"Project", projectPanelID},
	{"Problems", problemsPanelID},
	{"Git", gitPanelID},
	{"Commit", commitPanelID},
	{"Debug", debugPanelID},
	{"Tests", testPanelID},
	{"Database", dbPanelID},
	{"Chat", ""},
	{"Agent", ""},
}

// tileSlotName returns the label for digit n (1..9), "" otherwise.
func tileSlotName(n int) string {
	if n < 1 || n > 9 {
		return ""
	}
	return tileSlots[n].name
}

// toggleTileSlot implements Space 1..9: focused → collapse, visible → focus,
// hidden/collapsed → open and focus. It reuses the same show/collapse helpers
// as :tile and the tool strip.
func (c *Core) toggleTileSlot(n int) {
	if n < 1 || n > 9 {
		return
	}
	slot := tileSlots[n]
	switch n {
	case 8: // Chat: only when an ACP/RPC conversation exists.
		if c.chat.id == "" {
			c.info("no agent chat: start one with :agent acp -- <command> or :agent rpc pi")
			return
		}
		if c.chatFocused() {
			c.collapseTerminal(c.chat.id)
			return
		}
		if c.terminalIndex(c.chat.id) >= 0 {
			c.FocusTerminal(c.chat.id)
			return
		}
		c.reopenCollapsed(c.chat.id)
	case 9: // Agent/terminal: same behaviour as the ✦ tool-strip icon.
		c.toggleToolStripItem(toolStripItems[5])
	default:
		id := slot.id
		if c.terminal.id == id {
			c.collapseTerminal(id)
			return
		}
		if c.terminalIndex(id) >= 0 {
			c.FocusTerminal(id)
			return
		}
		switch id {
		case projectPanelID:
			c.showProjectPanel()
		case problemsPanelID:
			c.openProblems()
		case gitPanelID:
			c.openGitLog("")
		case commitPanelID:
			c.openCommit("")
		case debugPanelID:
			c.showDebugPanel(true)
		case testPanelID:
			c.showTestPanel(true)
		case dbPanelID:
			c.showDBPanel(true)
		}
	}
}
