package core

import (
	"strings"
	"testing"

	"github.com/DmitriiTrifonov/ezh/internal/term"
	"github.com/DmitriiTrifonov/ezh/internal/ui"
)

func TestTerminalExitReturnsToEditor(t *testing.T) {
	c, _ := newCore(t, "hello\n")
	frame := term.Frame{Width: 20, Height: 4, Cells: make([]ui.Cell, 20*4)}
	c.ShowTerminal("agent-1", "kimi", frame)
	if id, active := c.ActiveTerminal(); !active || id != "agent-1" {
		t.Fatalf("terminal not visible: %q %v", id, active)
	}

	if c.TerminalExited("other", 0) {
		t.Fatal("an exit of another agent must not change the view")
	}
	if _, active := c.ActiveTerminal(); !active {
		t.Fatal("the visible terminal was hidden by another agent's exit")
	}

	if !c.TerminalExited("agent-1", 0) {
		t.Fatal("the visible agent's exit was not handled")
	}
	if _, active := c.ActiveTerminal(); active {
		t.Fatal("the editor did not return after the agent exited")
	}
	if msg, isErr := c.Message(); isErr || !strings.Contains(msg, "agent-1 exited") {
		t.Fatalf("message %q, error=%v", msg, isErr)
	}

	// Typing now goes to the buffer, not to the dead PTY.
	keys(c, "A!<Esc>")
	if got := text(c); got != "hello!\n" {
		t.Fatalf("buffer after typing: %q", got)
	}
}

func TestF10ReturnsToEditor(t *testing.T) {
	c, _ := newCore(t, "hello\n")
	frame := term.Frame{Width: 20, Height: 4, Cells: make([]ui.Cell, 20*4)}
	c.ShowTerminal("agent-1", "kimi", frame)
	c.TerminalKey("<C-q>") // an unfinished detach prefix must not swallow F10
	if !c.TerminalKey("<F10>") {
		t.Fatal("F10 was not handled by the terminal panel")
	}
	if _, active := c.ActiveTerminal(); active {
		t.Fatal("F10 did not return to the editor")
	}
	keys(c, "A!<Esc>")
	if got := text(c); got != "hello!\n" {
		t.Fatalf("buffer after F10: %q", got)
	}
}

func TestCloseTerminalRemovesPanelWithoutFocus(t *testing.T) {
	c, _ := newCore(t, "hello\n")
	c.ShowTerminal("agent-1", "one", markedTerminalFrame('A'))
	c.ShowTerminal("agent-2", "two", markedTerminalFrame('B'))
	c.TerminalKey("<F10>") // the editor has focus, both panels stay visible
	c.TakeTerminalLayoutChange()

	if !c.CloseTerminal("agent-1") {
		t.Fatal("a visible panel was not closed while the editor had focus")
	}
	if sizes := c.TerminalSizes(); len(sizes) != 1 || sizes[0].ID != "agent-2" {
		t.Fatalf("panels after close = %#v", sizes)
	}
	if _, active := c.ActiveTerminal(); active {
		t.Fatal("closing a background panel changed keyboard focus")
	}
	if !c.TakeTerminalLayoutChange() {
		t.Fatal("closing a panel did not request a PTY resize")
	}

	if !c.CloseTerminal("agent-2") {
		t.Fatal("the last visible panel was not closed")
	}
	if sizes := c.TerminalSizes(); len(sizes) != 0 {
		t.Fatalf("panels after the last close = %#v", sizes)
	}
	if c.editorWidth() != c.w {
		t.Fatalf("editor width %d, want the full %d", c.editorWidth(), c.w)
	}
	var g ui.Grid
	c.Render(&g)
	if got := g.At(4, 0).Ch; got != 'h' {
		t.Fatalf("editor text after the last close = %q", got)
	}
	if got := g.At(20, 0).Ch; got != ' ' {
		t.Fatalf("closed panel still painted over the editor: %q", got)
	}
	if c.CloseTerminal("agent-2") {
		t.Fatal("closing an unknown panel reported success")
	}

	// Closing the focused full-screen panel also restores the whole window.
	c.ShowTerminal("agent-3", "three", markedTerminalFrame('C'))
	c.ToggleTerminalFull()
	if !c.CloseTerminal("agent-3") {
		t.Fatal("the full-screen panel was not closed")
	}
	if c.terminalFull || len(c.TerminalSizes()) != 0 {
		t.Fatalf("full-screen panel survived close: full=%v sizes=%#v", c.terminalFull, c.TerminalSizes())
	}
	if c.editorWidth() != c.w {
		t.Fatalf("editor width %d after closing full screen, want %d", c.editorWidth(), c.w)
	}
}

func TestTerminalFullScreenToggle(t *testing.T) {
	c, _ := newCore(t, "hello\n")
	c.ShowTerminal("agent-1", "one", markedTerminalFrame('A'))
	c.ShowTerminal("agent-2", "two", markedTerminalFrame('B'))
	c.TerminalKey("<F10>") // both panels stay tiled, the editor has focus

	keys(c, ":agent full<CR>")
	if id, active := c.ActiveTerminal(); !active || id != "agent-2" {
		t.Fatalf("full screen did not focus the last panel: %q %v", id, active)
	}
	if !c.TakeTerminalLayoutChange() {
		t.Fatal("entering full screen did not request a PTY resize")
	}
	if sizes := c.TerminalSizes(); len(sizes) != 1 || sizes[0].ID != "agent-2" || sizes[0].Width != 40 || sizes[0].Height != 9 {
		t.Fatalf("full-screen sizes = %#v", sizes)
	}
	var g ui.Grid
	c.Render(&g)
	if got := g.At(0, 0).Ch; got != 'B' {
		t.Fatalf("full-screen panel = %q, want B", got)
	}
	if got := g.At(4, 0).Ch; got == 'h' {
		t.Fatal("editor is still visible under the full-screen panel")
	}
	if got := g.At(30, 0).Ch; got != ' ' {
		t.Fatalf("full-screen panel does not cover the window: %q", got)
	}

	if !c.TerminalKey("<F10>") || c.terminalFull {
		t.Fatal("F10 did not return to the tiled layout")
	}
	if !c.TakeTerminalLayoutChange() {
		t.Fatal("leaving full screen did not request a PTY resize")
	}
	if sizes := c.TerminalSizes(); len(sizes) != 2 {
		t.Fatalf("tiled sizes after F10 = %#v", sizes)
	}
	c.Render(&g)
	if got := g.At(4, 0).Ch; got != 'h' {
		t.Fatalf("editor did not return beside the panels: %q", got)
	}
	if got := g.At(20, 5).Ch; got != 'B' {
		t.Fatalf("second panel disappeared from the tiled layout: %q", got)
	}
}

func TestTerminalFullCyclesAndWorksInCyrillicLayout(t *testing.T) {
	c, _ := newCore(t, "hello\n")
	c.ShowTerminal("agent-1", "one", markedTerminalFrame('A'))
	c.ShowTerminal("agent-2", "two", markedTerminalFrame('B'))

	if !c.TerminalKey("<C-q>") || !c.TerminalKey("а") {
		t.Fatal("Ctrl-q followed by the F key in a Cyrillic layout was not handled")
	}
	if id, _ := c.ActiveTerminal(); id != "agent-2" || !c.terminalFull {
		t.Fatalf("full screen did not expand agent-2: %q %v", id, c.terminalFull)
	}
	if !c.TerminalKey("<C-q>") || !c.TerminalKey("i") {
		t.Fatal("Ctrl-q i was not handled in full screen")
	}
	if id, _ := c.ActiveTerminal(); id != "agent-1" {
		t.Fatalf("focus did not cycle in full screen: %q", id)
	}
	sizes := c.TerminalSizes()
	if len(sizes) != 1 || sizes[0].ID != "agent-1" || sizes[0].Width != 40 {
		t.Fatalf("cycled full-screen sizes = %#v", sizes)
	}
	var g ui.Grid
	c.Render(&g)
	if got := g.At(0, 0).Ch; got != 'A' {
		t.Fatalf("cycled full-screen panel = %q, want A", got)
	}

	if !c.TerminalKey("<C-q>") || !c.TerminalKey("f") {
		t.Fatal("Ctrl-q f was not handled")
	}
	if c.terminalFull || len(c.TerminalSizes()) != 2 {
		t.Fatal("Ctrl-q f did not restore the tiled layout")
	}
}

func TestTerminalWheelGoesToAppWithMouseMode(t *testing.T) {
	c, _ := newCore(t, "hello\n")
	frame := markedTerminalFrame('A')
	frame.Mouse = true
	frame.MouseSGR = true
	c.ShowTerminal("agent-1", "kimi", frame)

	c.Mouse(Mouse{X: 20, Y: 2, Action: WheelUp})
	if top, _ := c.TerminalViewport("agent-1"); top != -1 {
		t.Fatalf("wheel scrolled ezh history while the app handles the mouse: %d", top)
	}
	ev, ok := c.TakeTerminalMouse()
	if !ok || ev.ID != "agent-1" || !ev.Wheel || ev.Button != 64 || !ev.SGR || ev.X != 0 || ev.Y != 2 {
		t.Fatalf("forwarded wheel = %+v, ok=%v", ev, ok)
	}

	// Full screen starts at the top-left corner, so app cells are screen cells.
	c.ToggleTerminalFull()
	c.Mouse(Mouse{X: 11, Y: 2, Action: WheelDown})
	ev, ok = c.TakeTerminalMouse()
	if !ok || !ev.Wheel || ev.Button != 65 || ev.X != 11 || ev.Y != 2 {
		t.Fatalf("forwarded full-screen wheel = %+v, ok=%v", ev, ok)
	}
}

func TestTerminalClicksGoToAppWithMouseMode(t *testing.T) {
	c, _ := newCore(t, "hello\n")
	frame := markedTerminalFrame('A')
	frame.Mouse = true
	frame.MouseSGR = true
	frame.MouseMotion = true
	c.ShowTerminal("agent-1", "kimi", frame)

	// A click inside the panel is forwarded to the app, not to the editor.
	c.Mouse(Mouse{X: 23, Y: 1, Action: Press})
	ev, ok := c.TakeTerminalMouse()
	if !ok || ev.Button != 0 || ev.Release || ev.Motion || ev.Wheel || ev.X != 3 || ev.Y != 1 {
		t.Fatalf("forwarded press = %+v, ok=%v", ev, ok)
	}
	c.Mouse(Mouse{X: 25, Y: 3, Action: Drag})
	ev, ok = c.TakeTerminalMouse()
	if !ok || !ev.Motion || ev.Button != 0 || ev.X != 5 || ev.Y != 3 {
		t.Fatalf("forwarded drag = %+v, ok=%v", ev, ok)
	}
	c.Mouse(Mouse{X: 25, Y: 3, Action: Release})
	ev, ok = c.TakeTerminalMouse()
	if !ok || !ev.Release || ev.X != 5 || ev.Y != 3 {
		t.Fatalf("forwarded release = %+v, ok=%v", ev, ok)
	}

	// Without motion tracking the drag is not forwarded.
	frame.MouseMotion = false
	c.ShowTerminal("agent-1", "kimi", frame)
	c.Mouse(Mouse{X: 23, Y: 1, Action: Drag})
	if _, ok := c.TakeTerminalMouse(); ok {
		t.Fatal("a drag was forwarded without motion tracking")
	}

	// With mouse reporting off nothing is forwarded.
	frame.Mouse = false
	c.ShowTerminal("agent-1", "kimi", frame)
	c.Mouse(Mouse{X: 23, Y: 1, Action: Press})
	if _, ok := c.TakeTerminalMouse(); ok {
		t.Fatal("a press was forwarded without mouse reporting")
	}
}

func TestTerminalCloseButtonRequestsAgentClose(t *testing.T) {
	c, _ := newCore(t, "hello\n")
	c.ShowTerminal("agent-1", "kimi", markedTerminalFrame('A'))

	// The close button is the last cell of the status bar.
	x, y, w, h := c.terminalRect(0)
	c.Mouse(Mouse{X: x + w - 1, Y: y + h - 1, Action: Press})
	req, ok := c.TakeAgentRequest()
	if !ok || req.Action != AgentClose || req.ID != "agent-1" {
		t.Fatalf("close button did not request AgentClose: %+v, ok=%v", req, ok)
	}
}

func TestTerminalCtrlRightClickHidesTile(t *testing.T) {
	c, _ := newCore(t, "hello\n")
	c.ShowTerminal("agent-1", "one", markedTerminalFrame('A'))
	c.ShowTerminal("agent-2", "two", markedTerminalFrame('B'))
	c.TerminalKey("<F10>") // editor focus, both panels stay visible
	c.TakeTerminalLayoutChange()

	// Ctrl+right-click on the second tile hides only that tile; the agent
	// keeps running, so no AgentClose request is made.
	x, y, _, _ := c.terminalRect(1)
	c.Mouse(Mouse{X: x + 2, Y: y + 1, Action: Context, Ctrl: true})
	if sizes := c.TerminalSizes(); len(sizes) != 1 || sizes[0].ID != "agent-1" {
		t.Fatalf("panels after ctrl+right-click = %#v", sizes)
	}
	if _, ok := c.TakeAgentRequest(); ok {
		t.Fatal("hiding a tile must not stop the agent")
	}
}

func TestTerminalCtrlQXClosesFocusedAgent(t *testing.T) {
	c, _ := newCore(t, "hello\n")
	c.ShowTerminal("agent-1", "kimi", markedTerminalFrame('A'))
	if !c.TerminalKey("<C-q>") || !c.TerminalKey("x") {
		t.Fatal("Ctrl-q x was not handled by the terminal panel")
	}
	req, ok := c.TakeAgentRequest()
	if !ok || req.Action != AgentClose || req.ID != "agent-1" {
		t.Fatalf("Ctrl-q x did not request AgentClose: %+v, ok=%v", req, ok)
	}
}

func TestTerminalHideMovesPanelToCollapsed(t *testing.T) {
	c, _ := newCore(t, "hello\n")
	c.ShowTerminal("agent-1", "kimi", markedTerminalFrame('A'))
	if len(c.collapsed) != 0 {
		t.Fatal("a visible panel is already collapsed")
	}
	c.TerminalKey("<C-q>")
	c.TerminalKey("a")
	if _, active := c.ActiveTerminal(); active {
		t.Fatal("the editor did not regain focus after hide")
	}
	if len(c.collapsed) != 1 || c.collapsed[0].id != "agent-1" || c.collapsed[0].title != "kimi" {
		t.Fatalf("collapsed = %#v", c.collapsed)
	}
	// Reopening removes the panel from the collapsed bar.
	c.ShowTerminal("agent-1", "kimi", markedTerminalFrame('A'))
	if len(c.collapsed) != 0 {
		t.Fatalf("collapsed after show = %#v", c.collapsed)
	}
}

func TestTerminalExitRemovesCollapsedPanel(t *testing.T) {
	c, _ := newCore(t, "hello\n")
	c.ShowTerminal("agent-1", "kimi", markedTerminalFrame('A'))
	c.TerminalKey("<C-q>")
	c.TerminalKey("a")
	if len(c.collapsed) != 1 {
		t.Fatalf("collapsed = %#v", c.collapsed)
	}
	c.TerminalExited("agent-1", 0)
	if len(c.collapsed) != 0 {
		t.Fatalf("collapsed after exit = %#v", c.collapsed)
	}
}

func TestCloseTerminalRemovesCollapsedPanel(t *testing.T) {
	c, _ := newCore(t, "hello\n")
	c.ShowTerminal("agent-1", "kimi", markedTerminalFrame('A'))
	c.TerminalKey("<C-q>")
	c.TerminalKey("a")
	if len(c.collapsed) != 1 {
		t.Fatalf("collapsed = %#v", c.collapsed)
	}
	c.CloseTerminal("agent-1")
	if len(c.collapsed) != 0 {
		t.Fatalf("collapsed after CloseTerminal = %#v", c.collapsed)
	}
}

func TestTerminalCollapsedChipClickReopens(t *testing.T) {
	c, _ := newCore(t, "hello\n")
	c.ShowTerminal("agent-1", "kimi", markedTerminalFrame('A'))
	c.TerminalKey("<C-q>")
	c.TerminalKey("a")
	var g ui.Grid
	c.Render(&g)
	if len(c.collapsedHits) != 1 {
		t.Fatalf("collapsed hits = %#v", c.collapsedHits)
	}
	hit := c.collapsedHits[0]
	c.Mouse(Mouse{X: hit.start, Y: c.h - 2, Action: Press})
	req, ok := c.TakeAgentRequest()
	if !ok || req.Action != AgentShow || req.ID != "agent-1" {
		t.Fatalf("chip click did not request AgentShow: %+v, ok=%v", req, ok)
	}
}

func TestCollapsedPanelRenderDoesNotAllocate(t *testing.T) {
	c, _ := newCore(t, "hello\n")
	c.ShowTerminal("agent-1", "kimi", markedTerminalFrame('A'))
	c.TerminalKey("<C-q>")
	c.TerminalKey("a")
	var g ui.Grid
	c.Render(&g) // warm up the reused hit slice
	if n := testing.AllocsPerRun(50, func() { c.Render(&g) }); n != 0 {
		t.Fatalf("Render with a collapsed panel allocated %.2f times per frame", n)
	}
}

func TestTerminalFullWithoutPanels(t *testing.T) {
	c, _ := newCore(t, "hello\n")
	keys(c, ":agent full<CR>")
	if msg, isErr := c.Message(); !isErr || !strings.Contains(msg, "no visible agent panels") {
		t.Fatalf("message %q, error=%v", msg, isErr)
	}
	keys(c, ":agent full extra<CR>")
	if msg, isErr := c.Message(); !isErr || !strings.Contains(msg, "usage: :agent full") {
		t.Fatalf("message %q, error=%v", msg, isErr)
	}
}

func TestEditorDetachWorksInCyrillicLayout(t *testing.T) {
	c, _ := newCore(t, "hello\n")
	c.Key("<C-q>")
	c.Key("в")
	if !c.Detach() {
		t.Fatal("Ctrl-q в in the editor did not request a detach")
	}
}

func TestTerminalKeysWorkInCyrillicLayout(t *testing.T) {
	c, _ := newCore(t, "hello\n")
	frame := term.Frame{Width: 20, Height: 4, Cells: make([]ui.Cell, 20*4)}

	c.ShowTerminal("agent-1", "kimi", frame)
	if !c.TerminalKey("<C-q>") || !c.TerminalKey("ф") {
		t.Fatal("Ctrl-q followed by the A key in a Cyrillic layout was not handled")
	}
	if _, active := c.ActiveTerminal(); active {
		t.Fatal("Ctrl-q ф did not return to the editor")
	}

	c.ShowTerminal("agent-1", "kimi", frame)
	if !c.TerminalKey("<C-q>") || !c.TerminalKey("в") {
		t.Fatal("Ctrl-q followed by the D key in a Cyrillic layout was not handled")
	}
	if !c.Detach() {
		t.Fatal("Ctrl-q в did not request a detach")
	}
}

func TestTerminalExitCodeIsReported(t *testing.T) {
	c, _ := newCore(t, "hello\n")
	frame := term.Frame{Width: 20, Height: 4, Cells: make([]ui.Cell, 20*4)}
	c.ShowTerminal("agent-1", "kimi", frame)
	c.TerminalExited("agent-1", 3)
	msg, isErr := c.Message()
	if !isErr || !strings.Contains(msg, "code 3") {
		t.Fatalf("message %q, error=%v", msg, isErr)
	}
}

func markedTerminalFrame(ch rune) term.Frame {
	frame := term.Frame{Width: 20, Height: 4, Cells: make([]ui.Cell, 20*4)}
	frame.Cells[0].Ch = ch
	return frame
}

func TestTerminalTilesBesideEditor(t *testing.T) {
	c, _ := newCore(t, "hello\n")
	c.ShowTerminal("agent-1", "kimi", markedTerminalFrame('A'))
	var g ui.Grid
	c.Render(&g)

	if got := g.At(4, 0).Ch; got != 'h' {
		t.Fatalf("editor is not visible beside the terminal: %q", got)
	}
	if got := g.At(20, 0).Ch; got != 'A' {
		t.Fatalf("terminal is not visible beside the editor: %q", got)
	}
	if got := g.At(19, 0).Ch; got != '│' {
		t.Fatalf("separator = %q, want │", got)
	}
	if c.editorWidth() >= c.w {
		t.Fatal("terminal layout did not affect editor geometry")
	}

	c.TerminalKey("<F10>")
	if len(c.TerminalSizes()) != 1 {
		t.Fatal("F10 hid the terminal instead of only returning focus")
	}
	c.Render(&g)
	if got := g.At(20, 0).Ch; got != 'A' {
		t.Fatalf("terminal disappeared after F10: %q", got)
	}
}

func TestVisibleTerminalsUpdateAndCycleFocus(t *testing.T) {
	c, _ := newCore(t, "hello\n")
	c.ShowTerminal("agent-1", "one", markedTerminalFrame('A'))
	c.ShowTerminal("agent-2", "two", markedTerminalFrame('B'))
	c.UpdateTerminal("agent-1", markedTerminalFrame('X'))
	c.UpdateTerminal("agent-2", markedTerminalFrame('Y'))

	if id, _ := c.ActiveTerminal(); id != "agent-2" {
		t.Fatalf("focused terminal = %q", id)
	}
	if !c.FocusNextTerminal() {
		t.Fatal("no terminal to focus")
	}
	if id, _ := c.ActiveTerminal(); id != "agent-1" {
		t.Fatalf("focus did not cycle to agent-1: %q", id)
	}
	var g ui.Grid
	c.Render(&g)
	if got := g.At(20, 0).Ch; got != 'X' {
		t.Fatalf("first panel = %q, want X", got)
	}
	if got := g.At(20, 5).Ch; got != 'Y' {
		t.Fatalf("second panel = %q, want Y", got)
	}
	if sizes := c.TerminalSizes(); len(sizes) != 2 || sizes[0].Height != 4 || sizes[1].Height != 4 {
		t.Fatalf("terminal sizes = %#v", sizes)
	}
}

func TestTerminalSizesStayPositiveWhenScreenIsTiny(t *testing.T) {
	c, _ := newCore(t, "hello\n")
	c.ShowTerminal("agent-1", "kimi", markedTerminalFrame('A'))
	for _, size := range [][2]int{{0, 0}, {1, 1}, {2, 1}, {1, 2}, {5, 3}, {80, 24}} {
		c.Resize(size[0], size[1])
		for _, s := range c.TerminalSizes() {
			if s.Width <= 0 || s.Height <= 0 {
				t.Fatalf("screen %dx%d: PTY size %dx%d is not positive", size[0], size[1], s.Width, s.Height)
			}
		}
		if w, h := c.TerminalSize(); w <= 0 || h <= 0 {
			t.Fatalf("screen %dx%d: focused PTY size %dx%d is not positive", size[0], size[1], w, h)
		}
	}
	c.Resize(1, 1)
	if !c.ToggleTerminalFull() {
		t.Fatal("full-screen panel did not open at 1x1")
	}
	for _, s := range c.TerminalSizes() {
		if s.Width <= 0 || s.Height <= 0 {
			t.Fatalf("full-screen PTY size %dx%d is not positive", s.Width, s.Height)
		}
	}
}

func TestTerminalDirectionsAndResize(t *testing.T) {
	for _, direction := range []string{"left", "right", "top", "bottom"} {
		t.Run(direction, func(t *testing.T) {
			c, _ := newCore(t, "hello\n")
			c.Resize(100, 40)
			c.ShowTerminal("agent-1", "kimi", markedTerminalFrame('A'))
			if err := c.SetTerminalDirection(direction); err != nil {
				t.Fatal(err)
			}
			x, y, w, h := c.terminalRect(0)
			ex, ey, ew, eh := c.editorArea()
			switch direction {
			case "left":
				if x != 0 || ex != w+1 || ew <= 0 {
					t.Fatalf("terminal=(%d,%d,%d,%d), editor=(%d,%d,%d,%d)", x, y, w, h, ex, ey, ew, eh)
				}
			case "right":
				if ex != 0 || x != ew+1 {
					t.Fatalf("terminal=(%d,%d,%d,%d), editor=(%d,%d,%d,%d)", x, y, w, h, ex, ey, ew, eh)
				}
			case "top":
				if y != 0 || ey != h+1 || eh <= 0 {
					t.Fatalf("terminal=(%d,%d,%d,%d), editor=(%d,%d,%d,%d)", x, y, w, h, ex, ey, ew, eh)
				}
			case "bottom":
				if ey != 0 || y != eh+1 {
					t.Fatalf("terminal=(%d,%d,%d,%d), editor=(%d,%d,%d,%d)", x, y, w, h, ex, ey, ew, eh)
				}
			}
			before := c.TerminalSizes()[0]
			c.ResizeTerminal(3)
			after := c.TerminalSizes()[0]
			if direction == "left" || direction == "right" {
				if after.Width != before.Width+3 {
					t.Fatalf("width %d -> %d", before.Width, after.Width)
				}
			} else if after.Height != before.Height+3 {
				t.Fatalf("height %d -> %d", before.Height, after.Height)
			}
			var g ui.Grid
			c.Render(&g)
		})
	}
}

func TestTerminalMouseFocusAndEditorContext(t *testing.T) {
	c, _ := newCore(t, "hello\n")
	c.ShowTerminal("agent-1", "kimi", markedTerminalFrame('A'))
	c.Mouse(Mouse{X: 20, Y: 0, Action: Context})
	if c.palette.kind != 0 {
		t.Fatal("right click in a terminal opened the editor menu")
	}
	c.Mouse(Mouse{X: 4, Y: 0, Action: Press})
	if _, active := c.ActiveTerminal(); active {
		t.Fatal("clicking the editor did not focus it")
	}
	if len(c.TerminalSizes()) != 1 {
		t.Fatal("clicking the editor hid the terminal")
	}
	c.Mouse(Mouse{X: 4, Y: 0, Action: Context})
	if c.palette.kind != paletteContext {
		t.Fatal("right click in the editor did not open its menu")
	}
}

func TestTerminalLayoutRenderDoesNotAllocate(t *testing.T) {
	c, _ := newCore(t, "hello\n")
	c.ShowTerminal("agent-1", "one", markedTerminalFrame('A'))
	c.ShowTerminal("agent-2", "two", markedTerminalFrame('B'))
	var g ui.Grid
	c.Render(&g)
	if n := testing.AllocsPerRun(50, func() { c.Render(&g) }); n != 0 {
		t.Fatalf("Render allocated %.2f times per frame", n)
	}
	c.ToggleTerminalFull()
	c.Render(&g)
	if n := testing.AllocsPerRun(50, func() { c.Render(&g) }); n != 0 {
		t.Fatalf("full-screen Render allocated %.2f times per frame", n)
	}
}

func TestTerminalMouseResizeDirections(t *testing.T) {
	for _, direction := range []string{"left", "right", "top", "bottom"} {
		t.Run(direction, func(t *testing.T) {
			c, _ := newCore(t, "hello\n")
			c.Resize(100, 40)
			c.ShowTerminal("agent-1", "kimi", markedTerminalFrame('A'))
			if err := c.SetTerminalDirection(direction); err != nil {
				t.Fatal(err)
			}
			before := c.TerminalSizes()[0]
			x, y := 50, 20
			dx, dy := 0, 0
			switch direction {
			case "left":
				x = c.terminalWidth()
				dx = 5
			case "right":
				x = c.w - c.terminalWidth() - 1
				dx = -5
			case "top":
				y = c.terminalHeight()
				dy = 5
			case "bottom":
				y = c.h - c.terminalHeight() - 1
				dy = -5
			}
			var g ui.Grid
			c.Render(&g)
			separator := '─'
			if direction == "left" || direction == "right" {
				separator = '│'
			}
			if got := g.At(x, y).Ch; got != separator {
				t.Fatalf("separator at (%d,%d) is %q, want %q", x, y, got, separator)
			}
			c.Mouse(Mouse{X: x, Y: y, Action: Press})
			c.Mouse(Mouse{X: x + dx, Y: y + dy, Action: Drag})
			c.Mouse(Mouse{X: x, Y: y, Action: Release})
			after := c.TerminalSizes()[0]
			if direction == "left" || direction == "right" {
				if after.Width <= before.Width {
					t.Fatalf("width %d -> %d", before.Width, after.Width)
				}
			} else if after.Height <= before.Height {
				t.Fatalf("height %d -> %d", before.Height, after.Height)
			}
		})
	}
}

func findHint(t *testing.T, c *Core, action panelHintAction) panelHintHit {
	t.Helper()
	for _, h := range c.panelHints {
		if h.action == action {
			return h
		}
	}
	t.Fatalf("panel hint action %d not rendered: %+v", action, c.panelHints)
	return panelHintHit{}
}

func TestPanelStatusHintsClickable(t *testing.T) {
	c, _ := newCore(t, "hello\n")
	c.Resize(140, 30)
	frame := markedTerminalFrame('A')
	frame.HistoryRows = 20
	c.ShowTerminal("agent-1", "sh", frame)
	if err := c.SetTerminalDirection("bottom"); err != nil {
		t.Fatal(err)
	}
	var g ui.Grid
	c.Render(&g)

	// Click "F10 editor" -> returns focus to editor.
	h := findHint(t, c, panelHintFocusEditor)
	c.Mouse(Mouse{X: h.x + 1, Y: h.y, Action: Press})
	if _, active := c.ActiveTerminal(); active {
		t.Fatal("clicking F10 editor did not return focus to editor")
	}

	// Refocus -> click "f full" -> fullscreen.
	c.FocusTerminal("agent-1")
	c.Render(&g)
	h = findHint(t, c, panelHintToggleFull)
	c.Mouse(Mouse{X: h.x + 1, Y: h.y, Action: Press})
	if !c.terminalFull {
		t.Fatal("clicking f full did not enter fullscreen")
	}

	// In fullscreen -> click "Ctrl-q f tile" -> tiled.
	c.Render(&g)
	h = findHint(t, c, panelHintToggleFull)
	c.Mouse(Mouse{X: h.x + 1, Y: h.y, Action: Press})
	if c.terminalFull {
		t.Fatal("clicking Ctrl-q f tile did not leave fullscreen")
	}

	// Scroll back -> click "Shift-PgDn live" -> live screen.
	c.scrollTerminal("agent-1", -5)
	if vp, ok := c.TerminalViewport("agent-1"); !ok || vp < 0 {
		t.Fatalf("expected scrollback viewport, got (%d, %v)", vp, ok)
	}
	c.Render(&g)
	h = findHint(t, c, panelHintLive)
	c.Mouse(Mouse{X: h.x + 1, Y: h.y, Action: Press})
	if vp, ok := c.TerminalViewport("agent-1"); !ok || vp != -1 {
		t.Fatalf("clicking Shift-PgDn live left viewport at (%d, %v), want -1", vp, ok)
	}

	// Click "Ctrl-q a hide" -> collapses panel.
	c.Render(&g)
	h = findHint(t, c, panelHintHide)
	c.Mouse(Mouse{X: h.x + 1, Y: h.y, Action: Press})
	if len(c.collapsed) != 1 || c.collapsed[0].id != "agent-1" {
		t.Fatalf("clicking Ctrl-q a hide collapsed = %+v", c.collapsed)
	}

	// Reopen and click "x close" -> queues AgentClose.
	c.ShowTerminal("agent-1", "sh", frame)
	c.Render(&g)
	h = findHint(t, c, panelHintClose)
	c.Mouse(Mouse{X: h.x + 1, Y: h.y, Action: Press})
	if req, ok := c.TakeAgentRequest(); !ok || req.Action != AgentClose || req.ID != "agent-1" {
		t.Fatalf("clicking x close queued (%+v, %v), want AgentClose agent-1", req, ok)
	}
}

func TestTestPanelHintsClickable(t *testing.T) {
	c, path := newTestCore(t, "hello.sh", "#!/bin/sh\necho hi\n")
	c.Resize(120, 30)
	keys(c, ":test<CR>")
	req, ok := c.TakeTestRequest()
	if !ok {
		t.Fatal("expected initial test request")
	}
	c.TestStarted("run-1", path, req.Case)

	// While running (unfocused panel): click "s stop" -> queues TestStop.
	var g ui.Grid
	c.Render(&g)
	h := findHint(t, c, panelHintTestStop)
	c.Mouse(Mouse{X: h.x + 1, Y: h.y, Action: Press})
	if stopReq, ok := c.TakeTestRequest(); !ok || stopReq.Action != TestStop {
		t.Fatalf("clicking s stop queued (%+v, %v), want TestStop", stopReq, ok)
	}

	// After finishing (unfocused panel): click "c copy" and "r rerun".
	c.TestFinished("run-1", path, req.Case.Name, 0, 0, "hi\n", "")
	c.Render(&g)
	h = findHint(t, c, panelHintTestCopy)
	c.Mouse(Mouse{X: h.x + 1, Y: h.y, Action: Press})
	if clip, ok := c.TakeClipboard(); !ok || clip != req.Case.Shell {
		t.Fatalf("clicking c copy clipboard = (%q, %v), want %q", clip, ok, req.Case.Shell)
	}
	h = findHint(t, c, panelHintTestRerun)
	c.Mouse(Mouse{X: h.x + 1, Y: h.y, Action: Press})
	if rerunReq, ok := c.TakeTestRequest(); !ok || rerunReq.Action != TestRun {
		t.Fatalf("clicking r rerun queued (%+v, %v), want TestRun", rerunReq, ok)
	}
}

func TestCommitFooterHintsClickable(t *testing.T) {
	c, _ := newCore(t, "hello\n")
	c.Resize(150, 30)
	c.git.root = t.TempDir()
	c.openCommit("feat: clickable")
	c.git.commit.files = []commitFile{{path: "main.go", included: true, status: "M"}}

	var g ui.Grid
	c.Render(&g)
	findCommitHint := func(action int) commitHintHit {
		t.Helper()
		for _, h := range c.git.commit.hints {
			if h.action == action {
				return h
			}
		}
		t.Fatalf("commit hint %d not rendered: %+v", action, c.git.commit.hints)
		return commitHintHit{}
	}

	// Click "Ctrl-a amends" -> toggles amend.
	h := findCommitHint(commitHintAmend)
	c.Mouse(Mouse{X: h.x + 1, Y: h.y, Action: Press})
	if !c.git.commit.amend {
		t.Fatal("clicking Ctrl-a amends did not toggle amend")
	}

	// Click "Ctrl-s commits" -> queues GitCommit.
	c.Render(&g)
	h = findCommitHint(commitHintCommit)
	c.Mouse(Mouse{X: h.x + 1, Y: h.y, Action: Press})
	if req, ok := c.TakeGitRequest(); !ok || req.Kind != GitCommit || !req.Amend {
		t.Fatalf("clicking Ctrl-s commits queued (%+v, %v), want GitCommit with Amend=true", req, ok)
	}

	// Reset busy and click "Esc cancels" -> closes commit tile.
	c.CommitFailed(nil)
	c.Render(&g)
	h = findCommitHint(commitHintCancel)
	c.Mouse(Mouse{X: h.x + 1, Y: h.y, Action: Press})
	if c.commitOpen() {
		t.Fatal("clicking Esc cancels did not close commit tile")
	}
}

func textTerminalFrame(w, h int, lines ...string) term.Frame {
	f := term.Frame{Width: w, Height: h, Cells: make([]ui.Cell, w*h)}
	for i := range f.Cells {
		f.Cells[i].Ch = ' '
	}
	for row, line := range lines {
		if row >= h {
			break
		}
		col := 0
		for _, r := range line {
			rw := ui.RuneWidth(r)
			if col+rw > w {
				break
			}
			f.Cells[row*w+col].Ch = r
			for k := 1; k < rw; k++ {
				f.Cells[row*w+col+k].Ch = 0
			}
			col += rw
		}
	}
	return f
}

func TestTerminalMouseSelectionAndCopy(t *testing.T) {
	c, _ := newCore(t, "hello\n")
	frame := textTerminalFrame(20, 6, "first line", "second 漢字", "third line")
	c.ShowTerminal("agent-1", "kimi", frame)
	x, y, _, _ := c.terminalRect(0)

	// Without selection, Ctrl-c is not consumed so the server forwards SIGINT.
	if c.TerminalKey("<C-c>") {
		t.Fatal("Ctrl-c without selection should pass through to PTY")
	}

	// Drag across two rows (including wide runes and trailing empty cells).
	c.Mouse(Mouse{X: x + 6, Y: y + 0, Action: Press})
	c.Mouse(Mouse{X: x + 10, Y: y + 1, Action: Drag})
	c.Mouse(Mouse{X: x + 10, Y: y + 1, Action: Release})

	// Highlighted cells use the selection background and render without allocations.
	var g ui.Grid
	c.Render(&g)
	if g.At(x+6, y).Style.Bg != c.theme.Selection.Bg {
		t.Fatal("selected PTY cell does not have selection background")
	}
	if g.At(x+5, y).Style.Bg == c.theme.Selection.Bg {
		t.Fatal("unselected PTY cell has selection background")
	}
	if allocs := testing.AllocsPerRun(20, func() { c.Render(&g) }); allocs != 0 {
		t.Fatalf("PTY selection render allocated %v times per frame", allocs)
	}

	// Ctrl-c (and Cmd-c/Ctrl-Shift-c mapped to <C-c>) copies and clears selection.
	if !c.TerminalKey("<C-c>") {
		t.Fatal("Ctrl-c with active PTY selection was not consumed")
	}
	want := "line\nsecond 漢字"
	if got, ok := c.TakeClipboard(); !ok || got != want {
		t.Fatalf("clipboard = (%q, %v), want (%q, true)", got, ok, want)
	}
	// Next Ctrl-c passes through to PTY again.
	if c.TerminalKey("<C-c>") {
		t.Fatal("Ctrl-c after copying should pass through to PTY")
	}

	// Reverse drag + right-click copies as well.
	c.Mouse(Mouse{X: x + 4, Y: y + 2, Action: Press})
	c.Mouse(Mouse{X: x + 0, Y: y + 2, Action: Drag})
	c.Mouse(Mouse{X: x + 0, Y: y + 2, Action: Release})
	c.Mouse(Mouse{X: x + 2, Y: y + 2, Action: Context})
	if got, ok := c.TakeClipboard(); !ok || got != "third" {
		t.Fatalf("right-click clipboard = (%q, %v), want (%q, true)", got, ok, "third")
	}
}

func TestTerminalShiftDragSelectsDespiteMouseMotion(t *testing.T) {
	c, _ := newCore(t, "hello\n")
	frame := textTerminalFrame(20, 6, "alpha beta gamma")
	frame.Mouse = true
	frame.MouseSGR = true
	frame.MouseMotion = true
	c.ShowTerminal("agent-1", "kimi", frame)
	x, y, _, _ := c.terminalRect(0)

	// Shift+drag selects locally instead of forwarding to the PTY app.
	c.Mouse(Mouse{X: x + 6, Y: y, Action: Press, Shift: true})
	c.Mouse(Mouse{X: x + 9, Y: y, Action: Drag, Shift: true})
	c.Mouse(Mouse{X: x + 9, Y: y, Action: Release, Shift: true})
	if _, ok := c.TakeTerminalMouse(); ok {
		t.Fatal("Shift+drag was forwarded to the PTY app")
	}
	if !c.TerminalKey("<C-c>") {
		t.Fatal("Ctrl-c did not copy Shift+drag PTY selection")
	}
	if got, ok := c.TakeClipboard(); !ok || got != "beta" {
		t.Fatalf("Shift+drag clipboard = (%q, %v), want (%q, true)", got, ok, "beta")
	}
}

func TestTerminalDragOutsidePanelClampsAndScrollClears(t *testing.T) {
	c, _ := newCore(t, "hello\n")
	frame := textTerminalFrame(20, 6, "hello world")
	frame.HistoryRows = 5
	c.ShowTerminal("agent-1", "kimi", frame)
	x, y, w, _ := c.terminalRect(0)

	// Start inside, release past the right edge.
	c.Mouse(Mouse{X: x + 6, Y: y, Action: Press})
	c.Mouse(Mouse{X: x + w + 5, Y: y, Action: Drag})
	c.Mouse(Mouse{X: x + w + 5, Y: y, Action: Release})
	if !c.terminals[0].sel.active || c.terminals[0].sel.dragging {
		t.Fatalf("selection after dragging outside = %+v", c.terminals[0].sel)
	}
	if got := selectedTerminalText(&c.terminals[0]); got != "world" {
		t.Fatalf("selected text = %q, want %q", got, "world")
	}

	// Scrolling clears the selection.
	c.Mouse(Mouse{X: x + 1, Y: y, Action: WheelUp})
	if c.terminals[0].sel.active {
		t.Fatal("wheel scroll did not clear PTY selection")
	}
}
