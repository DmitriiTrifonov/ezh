package core

import (
	"os"
)

// Layout is the per-project workspace the server remembers: open files, the
// active one, the tile side and which tool windows are docked. Agent PTYs and
// the ACP chat are not persisted because their processes do not survive a
// server restart.
type Layout struct {
	Version   int               `json:"version"`
	Tabs      []string          `json:"tabs,omitempty"`
	Active    string            `json:"active,omitempty"`
	Direction string            `json:"direction,omitempty"`
	Extent    int               `json:"extent,omitempty"`
	Sides     map[string]string `json:"sides,omitempty"`
	Extents   map[string]int    `json:"extents,omitempty"`
	Tiles     []string          `json:"tiles,omitempty"`
}

// Layout returns the workspace to restore next time. It runs on the core loop.
func (c *Core) Layout() Layout {
	c.syncTab()
	l := Layout{Version: 1, Direction: c.terminalDirection, Extent: c.terminalExtent}
	sides := make(map[string]string)
	for _, kind := range []panelKind{panelTerminal, panelProject, panelStructure, panelDebug, panelGit, panelChat, panelProblems, panelCommit, panelTest, panelDB} {
		if name := tileKindKey(kind); name != "" && c.tileSides[kind] != "" {
			sides[name] = c.tileSides[kind]
		}
	}
	if len(sides) > 0 {
		l.Sides = sides
	}
	extents := make(map[string]int)
	for _, side := range []string{"left", "right", "top", "bottom"} {
		if ext := c.tileExtents[dockIndex(side)]; ext > 0 {
			extents[side] = ext
		}
	}
	if len(extents) > 0 {
		l.Extents = extents
	}
	if c.activeTab >= 0 && c.activeTab < len(c.tabs) {
		l.Active = c.tabs[c.activeTab].doc.Path
	}
	seen := make(map[string]bool, len(c.tabs))
	for _, t := range c.tabs {
		p := t.doc.Path
		if p == "" || seen[p] {
			continue
		}
		seen[p] = true
		l.Tabs = append(l.Tabs, p)
	}
	for _, panel := range c.terminals {
		if name := panelKindName(panel.kind); name != "" {
			l.Tiles = append(l.Tiles, name)
		}
	}
	return l
}

// ApplyLayout restores a saved workspace. Files that disappeared are skipped,
// so a deleted or moved file never reopens as an empty buffer.
func (c *Core) ApplyLayout(l Layout) {
	switch l.Direction {
	case "left", "right", "top", "bottom":
		c.terminalDirection = l.Direction
		c.tileSides[panelTerminal] = l.Direction
	}
	if l.Extent > 0 {
		c.terminalExtent = l.Extent
		c.tileExtents[dockIndex(c.terminalDirection)] = l.Extent
	}
	for name, side := range l.Sides {
		if kind, ok := tileKindFromKey(name); ok {
			_ = c.setPanelKindSide(kind, side)
		}
	}
	for side, ext := range l.Extents {
		if ext > 0 {
			switch side {
			case "left", "right", "top", "bottom":
				c.tileExtents[dockIndex(side)] = ext
				if side == c.terminalDirection {
					c.terminalExtent = ext
				}
			}
		}
	}
	for _, path := range l.Tabs {
		if path == "" || path == c.doc.Path {
			continue
		}
		if _, err := os.Stat(path); err != nil {
			continue
		}
		if err := c.Open(path); err != nil {
			continue
		}
	}
	// A fresh session starts with an empty scratch buffer; drop it when the
	// saved workspace has real files.
	for i, t := range c.tabs {
		if t.doc.Path == "" && !t.doc.Dirty() && len(c.tabs) > 1 {
			c.closeTabIndex(i, false)
			break
		}
	}
	if l.Active != "" {
		for i, t := range c.tabs {
			if t.doc.Path == l.Active {
				c.switchTab(i)
				break
			}
		}
	}
	for _, name := range l.Tiles {
		switch name {
		case "project":
			if !c.projectOpen() {
				c.showProjectPanel()
			}
		case "structure":
			if !c.structureOpen() {
				c.showStructurePanel()
			}
		case "debug":
			if !c.debugOpen() {
				c.showDebugPanel(false)
			}
		case "git":
			if !c.gitOpen() && c.git.root != "" {
				c.openGitLog("")
			}
		case "problems":
			if !c.problemsOpen() {
				c.openProblems()
			}
		case "db":
			if !c.dbOpen() {
				c.showDBPanel(true)
			}
		}
	}
	c.FocusEditor()
}

// panelKindName is the persisted name of a tool window ("" for agent PTYs).
func panelKindName(k panelKind) string {
	switch k {
	case panelProject:
		return "project"
	case panelStructure:
		return "structure"
	case panelDebug:
		return "debug"
	case panelGit:
		return "git"
	case panelProblems:
		return "problems"
	case panelDB:
		return "db"
	}
	return ""
}

func tileKindKey(k panelKind) string {
	switch k {
	case panelTerminal:
		return "terminal"
	case panelProject:
		return "project"
	case panelStructure:
		return "structure"
	case panelDebug:
		return "debug"
	case panelGit:
		return "git"
	case panelChat:
		return "chat"
	case panelProblems:
		return "problems"
	case panelCommit:
		return "commit"
	case panelTest:
		return "test"
	case panelDB:
		return "db"
	}
	return ""
}

func tileKindFromKey(name string) (panelKind, bool) {
	switch name {
	case "terminal":
		return panelTerminal, true
	case "project":
		return panelProject, true
	case "structure":
		return panelStructure, true
	case "debug":
		return panelDebug, true
	case "git":
		return panelGit, true
	case "chat":
		return panelChat, true
	case "problems":
		return panelProblems, true
	case "commit":
		return panelCommit, true
	case "test":
		return panelTest, true
	case "db":
		return panelDB, true
	}
	return 0, false
}
