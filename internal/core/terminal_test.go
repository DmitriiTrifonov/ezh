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
