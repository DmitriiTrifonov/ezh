package core

import (
	"fmt"

	"github.com/DmitriiTrifonov/ezh/internal/ui"
)

const (
	agentMenuShow = iota + 1
	agentMenuGroup
	agentMenuAttach
	agentMenuDetach
	agentMenuRun
)

type agentTabHit struct {
	id    string
	x, y  int
	width int
}

func isAgentPanel(panel terminalState) bool {
	return panel.kind == panelTerminal || panel.kind == panelChat
}

func (c *Core) agentTabCount(side string) int {
	count := 0
	for _, panel := range c.terminals {
		if panel.tabbed && isAgentPanel(panel) && c.panelSide(panel) == side {
			count++
		}
	}
	return count
}

func (c *Core) agentTabID(side string) string {
	dock := dockIndex(side)
	if id := c.agentTabActive[dock]; id != "" {
		if index := c.terminalIndex(id); index >= 0 {
			panel := c.terminals[index]
			if panel.tabbed && isAgentPanel(panel) && c.panelSide(panel) == side {
				return id
			}
		}
	}
	if c.terminal.id != "" {
		if index := c.terminalIndex(c.terminal.id); index >= 0 {
			panel := c.terminals[index]
			if panel.tabbed && isAgentPanel(panel) && c.panelSide(panel) == side {
				c.agentTabActive[dock] = panel.id
				return panel.id
			}
		}
	}
	for _, panel := range c.terminals {
		if panel.tabbed && isAgentPanel(panel) && c.panelSide(panel) == side {
			c.agentTabActive[dock] = panel.id
			return panel.id
		}
	}
	c.agentTabActive[dock] = ""
	return ""
}

func (c *Core) panelVisible(index int) bool {
	panel := c.terminals[index]
	return !panel.tabbed || !isAgentPanel(panel) || c.agentTabID(c.panelSide(panel)) == panel.id
}

func (c *Core) agentTabRows(panel *terminalState) int {
	if panel.tabbed && isAgentPanel(*panel) && c.agentTabCount(c.panelSide(*panel)) > 1 {
		return 1
	}
	return 0
}

func (c *Core) selectAgentTab(id string) bool {
	index := c.terminalIndex(id)
	if index < 0 {
		return false
	}
	panel := &c.terminals[index]
	if !panel.tabbed || !isAgentPanel(*panel) {
		return false
	}
	side := c.panelSide(*panel)
	if c.agentTabID(side) != id {
		if previous := c.agentTabID(side); previous != id {
			if old := c.terminalIndex(previous); old >= 0 {
				c.terminals[old].sel.dragging = false
			}
		}
		c.agentTabActive[dockIndex(side)] = id
		c.terminalLayoutDirty = true
	}
	return true
}

func (c *Core) groupAgentTabs(side string) {
	for i := range c.terminals {
		panel := &c.terminals[i]
		if !isAgentPanel(*panel) || (side != "" && c.panelSide(*panel) != side) {
			continue
		}
		panel.tabbed = true
		if c.terminal.id == panel.id {
			c.terminal.tabbed = true
		}
	}
	for _, dockSide := range []string{"left", "right", "top", "bottom"} {
		if side == "" || side == dockSide {
			c.agentTabID(dockSide)
		}
	}
	c.terminalLayoutDirty = true
}

func (c *Core) attachAgentTab(id string) {
	index := c.terminalIndex(id)
	if index < 0 || !isAgentPanel(c.terminals[index]) {
		return
	}
	c.terminals[index].tabbed = true
	if c.terminal.id == id {
		c.terminal.tabbed = true
	}
	c.selectAgentTab(id)
	c.terminalLayoutDirty = true
}

func (c *Core) detachAgentTab(id string) {
	index := c.terminalIndex(id)
	if index < 0 || !c.terminals[index].tabbed {
		return
	}
	panel := &c.terminals[index]
	side := c.panelSide(*panel)
	panel.tabbed = false
	if c.agentTabActive[dockIndex(side)] == id {
		c.agentTabActive[dockIndex(side)] = ""
	}
	if c.terminal.id == id {
		c.terminal.tabbed = false
	}
	c.agentTabID(side)
	c.terminalLayoutDirty = true
}

func (c *Core) renderAgentTabs(g *ui.Grid, panel *terminalState, x, y, w int) {
	if c.agentTabRows(panel) == 0 {
		return
	}
	side := c.panelSide(*panel)
	active := c.agentTabID(side)
	g.Fill(x, y, w, 1, ' ', c.theme.Status)
	tab := 0
	count := c.agentTabCount(side)
	for i := range c.terminals {
		candidate := &c.terminals[i]
		if !candidate.tabbed || !isAgentPanel(*candidate) || c.panelSide(*candidate) != side {
			continue
		}
		start := x + tab*w/count
		end := x + (tab+1)*w/count
		style := c.theme.Status
		if candidate.id == active {
			style = c.theme.ModeNormal
		}
		g.Fill(start, y, max(end-start, 0), 1, ' ', style)
		cx := start
		if end-start > 2 {
			cx = g.Text(cx, y, end, " ", style)
			cx = g.Text(cx, y, end-1, candidate.title, style)
			g.Text(cx, y, end, " ", style)
		}
		c.agentTabHits = append(c.agentTabHits, agentTabHit{id: candidate.id, x: start, y: y, width: end - start})
		tab++
	}
}

func (c *Core) agentTabAt(x, y int) (string, bool) {
	for _, hit := range c.agentTabHits {
		if y == hit.y && x >= hit.x && x < hit.x+hit.width {
			return hit.id, true
		}
	}
	return "", false
}

func (c *Core) openAgentMenu(x, y int, targetID string) {
	c.palette = paletteState{kind: paletteAgents, title: " Agents ", x: x, y: y, width: 42}
	if targetID != "" {
		if index := c.terminalIndex(targetID); index >= 0 {
			panel := c.terminals[index]
			if panel.tabbed {
				c.palette.all = append(c.palette.all, paletteItem{label: "Detach into a separate tile", command: panel.id, action: agentMenuDetach})
			} else {
				label := "Attach to agent tabs"
				if c.agentTabCount(c.panelSide(panel)) == 0 {
					label = "Group agents on " + c.panelSide(panel)
				}
				c.palette.all = append(c.palette.all, paletteItem{label: label, command: panel.id, action: agentMenuAttach})
			}
		}
	} else {
		c.palette.all = append(c.palette.all, paletteItem{label: "Group visible agents by dock side", action: agentMenuGroup})
	}
	for _, panel := range c.terminals {
		if !isAgentPanel(panel) {
			continue
		}
		kind := "PTY"
		if panel.kind == panelChat {
			kind = "ACP"
		}
		detail := fmt.Sprintf("%s · %s", kind, c.panelSide(panel))
		if panel.tabbed {
			detail += " · tab"
		}
		label := panel.title
		if panel.id == c.terminal.id {
			label = "● " + label
		}
		c.palette.all = append(c.palette.all, paletteItem{label: label, detail: detail, command: panel.id, action: agentMenuShow})
	}
	for _, panel := range c.collapsed {
		if isComponentPanelID(panel.id) {
			continue
		}
		c.palette.all = append(c.palette.all, paletteItem{label: panel.title, detail: "collapsed", command: panel.id, action: agentMenuShow})
	}
	c.palette.all = append(c.palette.all, paletteItem{label: "Run agent", detail: ":agent run", action: agentMenuRun})
	c.palette.items = append(c.palette.items, c.palette.all...)
}

func (c *Core) agentMenuActivate(item paletteItem) {
	switch item.action {
	case agentMenuShow:
		if c.terminalIndex(item.command) >= 0 {
			c.FocusTerminal(item.command)
		} else {
			c.reopenCollapsed(item.command)
		}
	case agentMenuGroup:
		c.groupAgentTabs("")
	case agentMenuAttach:
		if index := c.terminalIndex(item.command); index >= 0 && c.agentTabCount(c.panelSide(c.terminals[index])) == 0 {
			c.groupAgentTabs(c.panelSide(c.terminals[index]))
			c.selectAgentTab(item.command)
		} else {
			c.attachAgentTab(item.command)
		}
		if c.terminal.id != item.command {
			c.FocusTerminal(item.command)
		}
	case agentMenuDetach:
		c.detachAgentTab(item.command)
		c.FocusTerminal(item.command)
	case agentMenuRun:
		c.agentReq = &AgentRequest{Action: AgentRun}
	}
}
