package core

import (
	"strings"
	"testing"
)

// TestTileShortcuts cycles the project tile through hidden → focused → hidden
// with Space 1, both from the editor and from inside the focused tile.
func TestTileShortcuts(t *testing.T) {
	c, _ := newCore(t, "package main\n")
	// Hidden: Space 1 opens and focuses the tile.
	keys(c, " 1")
	if !c.projectOpen() || !c.projectFocused() {
		t.Fatal("Space 1 did not open and focus the project tile")
	}
	// Focused: Space 1 inside the tile collapses it.
	keys(c, " 1")
	if c.projectOpen() {
		t.Fatal("Space 1 did not collapse the focused project tile")
	}
	// Hidden again: Space 1 reopens it.
	keys(c, " 1")
	if !c.projectOpen() || !c.projectFocused() {
		t.Fatal("Space 1 did not reopen the project tile")
	}
	// Visible but unfocused: Space 1 focuses it without closing it.
	c.FocusEditor()
	keys(c, " 1")
	if !c.projectOpen() || !c.projectFocused() {
		t.Fatal("Space 1 did not focus the visible project tile")
	}
}

func TestTileShortcutsSelectKeymap(t *testing.T) {
	c, _ := newCore(t, "package main\n")
	keys(c, ":keys select<CR>")
	keys(c, " 1")
	if !c.projectOpen() || !c.projectFocused() {
		t.Fatal("Space 1 did not open the project tile under the select keymap")
	}
	keys(c, " 1")
	if c.projectOpen() {
		t.Fatal("Space 1 did not collapse the project tile under the select keymap")
	}
}

func TestTileShortcutsComponentSlots(t *testing.T) {
	c, _ := newCore(t, "package main\n")
	for _, slot := range []struct {
		digit string
		open  func() bool
	}{
		{" 3", c.problemsOpen},
		{" 6", c.debugOpen},
		{" 7", c.testOpen},
		{" 8", c.dbOpen},
	} {
		keys(c, slot.digit)
		if !slot.open() {
			t.Fatalf("Space%s did not open its tile", slot.digit)
		}
		keys(c, slot.digit) // focused tile: collapse
		if slot.open() {
			t.Fatalf("Space%s did not collapse the focused tile", slot.digit)
		}
	}
}

func TestTileShortcutsChat(t *testing.T) {
	c, _ := newCore(t, "package main\n")
	keys(c, " 9")
	msg, _ := c.Message()
	if !strings.Contains(msg, "no chat or terminal panel") {
		t.Fatalf("Space 9 without a chat said %q", msg)
	}
	c.chat.id = "chat-1"
	c.showPanel(terminalState{id: "chat-1", title: "Chat", kind: panelChat})
	c.FocusEditor()
	keys(c, " 9")
	if !c.chatFocused() {
		t.Fatal("Space 9 did not focus the chat tile")
	}
	// Space stays a text key inside the chat tile, so Space 9 types instead
	// of collapsing the tile.
	keys(c, " 9")
	if c.chat.input != " 9" {
		t.Fatalf("chat input %q, want %q", c.chat.input, " 9")
	}
	if !c.chatFocused() {
		t.Fatal("Space 9 inside the chat tile must not focus anything else")
	}
}

func TestTileShortcutsOutsideGitRepo(t *testing.T) {
	c, _ := newCore(t, "package main\n")
	keys(c, " 4")
	if msg, isErr := c.Message(); !isErr || !strings.Contains(msg, "git") {
		t.Fatalf("Space 4 outside a git repo said %q (err %v)", msg, isErr)
	}
	if c.terminalIndex(gitPanelID) >= 0 {
		t.Fatal("Space 4 opened the git tile outside a git repo")
	}
}

func TestTileShortcutSlotTwoReserved(t *testing.T) {
	c, _ := newCore(t, "package main\n")
	keys(c, " 2")
	msg, isErr := c.Message()
	if isErr || !strings.Contains(msg, "Space 2") {
		t.Fatalf("Space 2 said %q (err %v)", msg, isErr)
	}
}
