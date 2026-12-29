package core

import (
	"testing"

	"github.com/DmitriiTrifonov/ezh/internal/ui"
)

func TestAgentTabsSwitchAndDetachPTY(t *testing.T) {
	c, _ := newCore(t, "hello\n")
	c.Resize(100, 30)
	c.ShowTerminal("agent-1", "one", markedTerminalFrame('A'))
	c.ShowTerminal("agent-2", "two", markedTerminalFrame('B'))
	c.groupAgentTabs("right")

	sizes := c.TerminalSizes()
	if len(sizes) != 1 || sizes[0].ID != "agent-2" {
		t.Fatalf("grouped PTY sizes = %#v, want only active agent-2", sizes)
	}
	var g ui.Grid
	c.Render(&g)
	if len(c.agentTabHits) != 2 {
		t.Fatalf("agent tab hits = %#v, want two tabs", c.agentTabHits)
	}
	x, y, _, _ := c.terminalRect(c.terminalIndex("agent-2"))
	if got := g.At(x, y+1).Ch; got != 'B' {
		t.Fatalf("active tab content = %q, want B below the tab strip", got)
	}

	var first agentTabHit
	for _, hit := range c.agentTabHits {
		if hit.id == "agent-1" {
			first = hit
		}
	}
	if first.id == "" {
		t.Fatal("agent-1 tab was not rendered")
	}
	c.Mouse(Mouse{X: first.x, Y: first.y, Action: Press})
	if id, _ := c.ActiveTerminal(); id != "agent-1" {
		t.Fatalf("tab click focused %q, want agent-1", id)
	}
	sizes = c.TerminalSizes()
	if len(sizes) != 1 || sizes[0].ID != "agent-1" {
		t.Fatalf("PTY sizes after tab switch = %#v", sizes)
	}
	c.Render(&g)
	if got := g.At(x, y+1).Ch; got != 'A' {
		t.Fatalf("content after tab switch = %q, want A", got)
	}
	if n := testing.AllocsPerRun(50, func() { c.Render(&g) }); n != 0 {
		t.Fatalf("Render with agent tabs allocated %.2f times per frame", n)
	}

	c.detachAgentTab("agent-1")
	if c.terminals[c.terminalIndex("agent-1")].tabbed {
		t.Fatal("detached PTY is still tabbed")
	}
	if sizes = c.TerminalSizes(); len(sizes) != 2 {
		t.Fatalf("PTY sizes after detach = %#v, want two separate tiles", sizes)
	}
}

func TestAgentIconContextMenuSwitchesAndGroups(t *testing.T) {
	c, _ := newCore(t, "hello\n")
	c.cfg.ToolStrip = true
	c.Resize(100, 30)
	c.ShowTerminal("agent-1", "one", markedTerminalFrame('A'))
	c.ShowTerminal("agent-2", "two", markedTerminalFrame('B'))
	var g ui.Grid
	c.Render(&g)

	agentY := c.toolStripY[toolStripRowOf("agent")]
	c.Mouse(Mouse{X: toolStripIconX, Y: agentY, Action: Context})
	if c.palette.kind != paletteAgents {
		t.Fatalf("agent icon right-click opened palette %v", c.palette.kind)
	}
	for i, item := range c.palette.items {
		if item.action == agentMenuShow && item.command == "agent-1" {
			c.palette.selected = i
		}
	}
	c.paletteActivate()
	if id, _ := c.ActiveTerminal(); id != "agent-1" {
		t.Fatalf("agent menu focused %q, want agent-1", id)
	}

	c.Mouse(Mouse{X: toolStripIconX, Y: agentY, Action: Context})
	for i, item := range c.palette.items {
		if item.action == agentMenuGroup {
			c.palette.selected = i
		}
	}
	c.paletteActivate()
	if !c.terminals[0].tabbed || !c.terminals[1].tabbed {
		t.Fatalf("group menu did not group both agents: %#v", c.terminals)
	}

	c.SetAgentStatus(2, 0)
	c.Render(&g)
	if c.agentsStatusEnd <= c.agentsStatusStart {
		t.Fatal("agent status indicator was not rendered")
	}
	originX, originY, _, height := c.editorArea()
	c.Mouse(Mouse{
		X: originX + c.editorX() + c.agentsStatusStart, Y: originY + height - 2, Action: Context,
	})
	if c.palette.kind != paletteAgents {
		t.Fatal("right-click on the agent status indicator did not open the agent menu")
	}
}

func TestAgentStatusContextMenuDetachesTab(t *testing.T) {
	c, _ := newCore(t, "hello\n")
	c.ShowTerminal("agent-1", "one", markedTerminalFrame('A'))
	c.ShowTerminal("agent-2", "two", markedTerminalFrame('B'))
	c.groupAgentTabs("right")
	var g ui.Grid
	c.Render(&g)

	index := c.terminalIndex("agent-2")
	x, y, w, h := c.terminalRect(index)
	c.Mouse(Mouse{X: x + w - 2, Y: y + h - 1, Action: Context})
	if c.palette.kind != paletteAgents || len(c.palette.items) == 0 || c.palette.items[0].action != agentMenuDetach {
		t.Fatalf("tab status menu = %#v", c.palette.items)
	}
	c.paletteActivate()
	if c.terminals[c.terminalIndex("agent-2")].tabbed {
		t.Fatal("status menu did not detach agent-2")
	}
}

func TestMultipleACPChatsStayInTabsAndKeepState(t *testing.T) {
	c, _ := newCore(t, "hello\n")
	c.ShowChat("acp-1", "first", []string{"first message"}, false, "ready")
	c.chat.input = "first draft"
	c.ShowChat("acp-2", "second", []string{"second message"}, false, "ready")

	first, second := c.terminalIndex("acp-1"), c.terminalIndex("acp-2")
	if first < 0 || second < 0 {
		t.Fatalf("opening second ACP removed a chat: first=%d second=%d", first, second)
	}
	if !c.terminals[first].tabbed || !c.terminals[second].tabbed {
		t.Fatalf("ACP chats were not grouped: %#v", c.terminals)
	}
	if c.panelVisible(first) || !c.panelVisible(second) {
		t.Fatalf("unexpected visible ACP tabs: first=%v second=%v", c.panelVisible(first), c.panelVisible(second))
	}
	c.chat.input = "second draft"
	c.ChatLine("acp-1", "background update")
	c.SetChatBusy("acp-1", true, "working")

	c.FocusTerminal("acp-1")
	req, ok := c.TakeAgentRequest()
	if !ok || req.Action != AgentShow || req.ID != "acp-1" {
		t.Fatalf("ACP tab switch request = %+v, ok=%v", req, ok)
	}
	c.ShowChat("acp-1", "first", []string{"first message", "background update"}, true, "working")
	if c.chat.input != "first draft" {
		t.Fatalf("first chat draft = %q", c.chat.input)
	}
	if saved := c.chatSnapshots["acp-2"]; saved.input != "second draft" {
		t.Fatalf("second chat saved draft = %q", saved.input)
	}

	c.ShowChat("acp-2", "second", []string{"second message"}, false, "ready")
	if c.chat.input != "second draft" {
		t.Fatalf("second chat draft after switching back = %q", c.chat.input)
	}
	var g ui.Grid
	c.Render(&g)
	if len(c.agentTabHits) != 2 {
		t.Fatalf("ACP tab hits = %#v, want two", c.agentTabHits)
	}
}
