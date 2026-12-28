package core

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DmitriiTrifonov/ezh/internal/config"
	"github.com/DmitriiTrifonov/ezh/internal/term"
)

func TestTileSlotTogglesProject(t *testing.T) {
	c, _ := newCore(t, "hello\n")
	// Hidden → opens and focuses.
	keys(c, " 1")
	if !c.projectOpen() || c.terminal.id != projectPanelID {
		t.Fatalf("Space 1 did not open the project tile: open=%v focus=%q", c.projectOpen(), c.terminal.id)
	}
	// Focused → hides; Space arms the leader inside the tile.
	keys(c, " ")
	if !c.leader {
		t.Fatal("Space did not arm the tool window leader inside the project tile")
	}
	keys(c, "1")
	if c.projectOpen() {
		t.Fatal("Space 1 did not hide the focused project tile")
	}
	// Hidden → opens again.
	keys(c, " 1")
	if !c.projectOpen() {
		t.Fatal("Space 1 did not reopen the project tile")
	}
	// Esc returns focus to the editor; Space 1 focuses the visible tile.
	keys(c, "<Esc>")
	if c.terminal.id != "" {
		t.Fatal("Esc did not return focus to the editor")
	}
	keys(c, " 1")
	if !c.projectOpen() || c.terminal.id != projectPanelID {
		t.Fatal("Space 1 did not focus the visible project tile")
	}
	// Esc cancels a pending leader inside the tile.
	keys(c, " ")
	if !c.leader {
		t.Fatal("Space did not arm the leader inside the project tile")
	}
	keys(c, "<Esc>")
	if c.leader {
		t.Fatal("Esc did not cancel the pending leader")
	}
}

func TestTileSlotSelectKeymap(t *testing.T) {
	path := filepath.Join(t.TempDir(), "main.go")
	if err := os.WriteFile(path, []byte("hello\n"), 0o640); err != nil {
		t.Fatal(err)
	}
	cfg := config.Default().Editor
	cfg.Keys = "select"
	cfg.ToolStrip = false
	cfg.MouseScroll = "cursor"
	c, err := New(cfg, path)
	if err != nil {
		t.Fatal(err)
	}
	c.Resize(40, 10)
	keys(c, " 1")
	if !c.projectOpen() || c.terminal.id != projectPanelID {
		t.Fatalf("select: Space 1 did not open the project tile: open=%v focus=%q", c.projectOpen(), c.terminal.id)
	}
	keys(c, " 1")
	if c.projectOpen() {
		t.Fatal("select: Space 1 did not hide the focused project tile")
	}
}

func TestTileSlotComponentTiles(t *testing.T) {
	c, _ := newCore(t, "hello\n")
	keys(c, " 3")
	if !c.problemsOpen() || c.terminal.id != problemsPanelID {
		t.Fatalf("Space 3 did not open the problems tile: open=%v focus=%q", c.problemsOpen(), c.terminal.id)
	}
	keys(c, "<Esc>")
	keys(c, " 6")
	if !c.debugOpen() || c.terminal.id != debugPanelID {
		t.Fatalf("Space 6 did not open the debug tile: open=%v focus=%q", c.debugOpen(), c.terminal.id)
	}
	// The debug tile keeps Space for its own collapse.
	keys(c, " ")
	if c.debugOpen() {
		t.Fatal("Space did not collapse the debug tile")
	}
	keys(c, " 7")
	if !c.testOpen() || c.terminal.id != testPanelID {
		t.Fatalf("Space 7 did not open the tests tile: open=%v focus=%q", c.testOpen(), c.terminal.id)
	}
	keys(c, "<Esc>")
	keys(c, " 8")
	if !c.dbOpen() || c.terminal.id != dbPanelID {
		t.Fatalf("Space 8 did not open the database tile: open=%v focus=%q", c.dbOpen(), c.terminal.id)
	}
	// Slot 2 (Structure) is skipped gracefully, slot 4 needs a repository.
	keys(c, "<Esc>")
	keys(c, " 2")
	if !strings.Contains(c.msg, "structure") {
		t.Fatalf("Space 2 message = %q, want a structure note", c.msg)
	}
	keys(c, " 4")
	if c.gitOpen() || !strings.Contains(c.msg, "not a git repository") {
		t.Fatalf("Space 4 outside a repository: open=%v msg=%q", c.gitOpen(), c.msg)
	}
}

func TestTileSlotGitAndCommit(t *testing.T) {
	c, path := newCore(t, "hello\n")
	c.SetGitRepo(filepath.Dir(path))
	keys(c, " 4")
	if !c.gitOpen() || c.terminal.id != gitPanelID {
		t.Fatalf("Space 4 did not open the git tile: open=%v focus=%q", c.gitOpen(), c.terminal.id)
	}
	keys(c, "<Esc>")
	keys(c, " 5")
	if !c.commitOpen() || c.terminal.id != commitPanelID {
		t.Fatalf("Space 5 did not open the commit tile: open=%v focus=%q", c.commitOpen(), c.terminal.id)
	}
	for {
		if _, ok := c.TakeGitRequest(); !ok {
			break
		}
	}
}

func TestTileSlotAgent(t *testing.T) {
	c, _ := newCore(t, "hello\n")
	// No agent panel at all: asks the server to run one.
	keys(c, " 9")
	req, ok := c.TakeAgentRequest()
	if !ok || req.Action != AgentRun {
		t.Fatalf("Space 9 did not request an agent run: %+v %v", req, ok)
	}
	// A focused PTY panel hides.
	c.ShowTerminal("a1", "agent", term.Frame{})
	if c.terminal.id != "a1" {
		t.Fatal("ShowTerminal did not focus the agent panel")
	}
	keys(c, " 9")
	if c.terminalIndex("a1") >= 0 {
		t.Fatal("Space 9 did not hide the focused agent panel")
	}
	// A collapsed agent reopens through the server.
	keys(c, " 9")
	req, ok = c.TakeAgentRequest()
	if !ok || req.Action != AgentShow || req.ID != "a1" {
		t.Fatalf("Space 9 did not ask to show the collapsed agent: %+v %v", req, ok)
	}
	// Visible but unfocused: focuses.
	c.ShowTerminal("a1", "agent", term.Frame{})
	c.FocusEditor()
	keys(c, " 9")
	if c.terminal.id != "a1" {
		t.Fatalf("Space 9 did not focus the visible agent panel: focus=%q", c.terminal.id)
	}
	// The ACP chat toggles the same way.
	c.chat.id = "chat1"
	keys(c, " 9")
	req, ok = c.TakeAgentRequest()
	if !ok || req.Action != AgentShow || req.ID != "chat1" {
		t.Fatalf("Space 9 did not ask to show the chat: %+v %v", req, ok)
	}
	c.showPanel(terminalState{id: "chat1", title: "Chat", kind: panelChat})
	c.FocusEditor()
	keys(c, " 9")
	if c.terminal.id != "chat1" {
		t.Fatalf("Space 9 did not focus the visible chat: focus=%q", c.terminal.id)
	}
	// The chat tile keeps Space for its input, so the digits do not toggle
	// it from there; Esc hides it instead.
	keys(c, " 9")
	if c.terminalIndex("chat1") < 0 {
		t.Fatal("Space 9 should not toggle the focused chat tile")
	}
	keys(c, "<Esc>")
	if c.terminalIndex("chat1") >= 0 {
		t.Fatal("Esc did not hide the chat tile")
	}
}
