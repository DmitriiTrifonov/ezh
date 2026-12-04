package core

import (
	"testing"

	"github.com/DmitriiTrifonov/ezh/internal/ui"
)

func TestTerminalScrollbackKeysAndMouse(t *testing.T) {
	c, _ := newCore(t, "hello\n")
	frame := markedTerminalFrame('L')
	frame.HistoryRows = 20
	frame.CursorVisible = true
	c.ShowTerminal("agent-1", "kimi", frame)

	if !c.TerminalKey("<S-PgUp>") {
		t.Fatal("Shift-PgUp was sent to the PTY")
	}
	if top, ok := c.TerminalViewport("agent-1"); !ok || top != 17 {
		t.Fatalf("viewport after Shift-PgUp = %d, %v; want 17", top, ok)
	}
	scrolled := markedTerminalFrame('H')
	scrolled.HistoryRows = 20
	scrolled.Scrolled = true
	scrolled.ScrollTop = 17
	c.UpdateTerminal("agent-1", scrolled)
	var g ui.Grid
	cur := c.Render(&g)
	if got := g.At(20, 0).Ch; got != 'H' {
		t.Fatalf("history cell = %q, want H", got)
	}
	if cur.Shape != ui.CursorHidden {
		t.Fatal("the live terminal cursor is visible in scrollback")
	}

	c.Mouse(Mouse{X: 20, Y: 0, Action: WheelUp})
	if top, _ := c.TerminalViewport("agent-1"); top != 14 {
		t.Fatalf("viewport after wheel up = %d, want 14", top)
	}
	c.Mouse(Mouse{X: 20, Y: 0, Action: WheelDown})
	if top, _ := c.TerminalViewport("agent-1"); top != 17 {
		t.Fatalf("viewport after wheel down = %d, want 17", top)
	}
	if !c.TerminalKey("<S-PgDn>") {
		t.Fatal("Shift-PgDn was sent to the PTY")
	}
	if top, _ := c.TerminalViewport("agent-1"); top != -1 {
		t.Fatalf("viewport after returning to live output = %d, want -1", top)
	}
}

func TestTerminalScrollbackRenderDoesNotAllocate(t *testing.T) {
	c, _ := newCore(t, "hello\n")
	frame := markedTerminalFrame('H')
	frame.HistoryRows = 20
	frame.Scrolled = true
	frame.ScrollTop = 10
	c.ShowTerminal("agent-1", "kimi", frame)
	var g ui.Grid
	c.Render(&g)
	if n := testing.AllocsPerRun(50, func() { c.Render(&g) }); n != 0 {
		t.Fatalf("Render allocated %.2f times per frame", n)
	}
}
