package core

import (
	"strings"
	"testing"
)

func TestToolWindowShortcutsCycle(t *testing.T) {
	c, _ := newCore(t, "package main\n")
	// Hidden → Space 1 opens and focuses the project tile.
	keys(c, " 1")
	if !c.projectOpen() || !c.projectFocused() {
		t.Fatal("Space 1 did not open and focus the project tile")
	}
	// Focused → Space 1 hides it into the collapsed bar.
	keys(c, " 1")
	if c.terminalIndex(projectPanelID) >= 0 {
		t.Fatal("Space 1 did not hide the focused project tile")
	}
	if !c.panelCollapsed(projectPanelID) {
		t.Fatal("the hidden project tile is not in the collapsed bar")
	}
	// Hidden → Space 1 reopens it from the collapsed bar.
	keys(c, " 1")
	if !c.projectOpen() || !c.projectFocused() {
		t.Fatal("Space 1 did not reopen the collapsed project tile")
	}
	// Visible but unfocused → Space 1 focuses it without hiding.
	c.FocusEditor()
	keys(c, " 1")
	if !c.projectOpen() || !c.projectFocused() {
		t.Fatal("Space 1 did not focus the visible project tile")
	}
	// And once more from the focused tile hides it again.
	keys(c, " 1")
	if c.terminalIndex(projectPanelID) >= 0 {
		t.Fatal("the second Space 1 did not hide the project tile")
	}
}

func TestToolWindowShortcutsFocusUnfocused(t *testing.T) {
	c, _ := newCore(t, "package main\n")
	keys(c, " 1")
	if !c.projectFocused() {
		t.Fatal("Space 1 did not focus the project tile")
	}
	// Inside the focused tile the same prefix opens another tool window.
	keys(c, " 3")
	if !c.problemsOpen() || c.terminal.id != problemsPanelID {
		t.Fatal("Space 3 inside the project tile did not open and focus problems")
	}
	c.FocusEditor()
	keys(c, " 1")
	if c.terminal.id != projectPanelID {
		t.Fatal("Space 1 did not focus the visible project tile")
	}
	keys(c, " 3")
	if c.terminal.id != problemsPanelID {
		t.Fatal("Space 3 did not focus the visible problems tile")
	}
}

func TestToolWindowPrefixCancelledByOtherKey(t *testing.T) {
	c, _ := newCore(t, "package main\n")
	keys(c, " 1")
	if !c.projectFocused() {
		t.Fatal("setup: project tile not focused")
	}
	keys(c, " j")
	if c.toolPrefix {
		t.Fatal("a non-digit key must cancel the tool window prefix")
	}
	if !c.projectFocused() || c.terminalIndex(projectPanelID) < 0 {
		t.Fatal("the cancelled prefix changed the tile state")
	}
}

func TestToolSpaceAllowed(t *testing.T) {
	c, _ := newCore(t, "package main\n")
	if c.toolSpaceAllowed() {
		t.Fatal("Space must not arm the prefix in the editor")
	}
	// Tiles that use Space themselves keep it.
	for _, panel := range []terminalState{
		{id: commitPanelID, title: "Commit", kind: panelCommit},
		{id: debugPanelID, title: "Debug", kind: panelDebug},
		{id: "chat1", title: "Chat", kind: panelChat},
	} {
		c.showPanel(panel)
		if c.toolSpaceAllowed() {
			t.Fatalf("Space must stay with the %s tile", panel.title)
		}
	}
	c.showPanel(terminalState{id: dbPanelID, title: "Database", kind: panelDB})
	if !c.toolSpaceAllowed() {
		t.Fatal("the database tile outside editing should arm the prefix")
	}
	c.db.editing = true
	if c.toolSpaceAllowed() {
		t.Fatal("the database tile while editing keeps Space for text")
	}
	c.db.editing = false
	c.showPanel(terminalState{id: gitPanelID, title: "Git", kind: panelGit})
	if !c.toolSpaceAllowed() {
		t.Fatal("the git tile should arm the prefix")
	}
	c.git.branchForm.active = true
	if c.toolSpaceAllowed() {
		t.Fatal("the git branch form keeps Space for the branch name")
	}
	c.git.branchForm.active = false
	c.showPanel(terminalState{id: testPanelID, title: "Tests", kind: panelTest})
	if !c.toolSpaceAllowed() {
		t.Fatal("the tests tile should arm the prefix")
	}
}

func TestToolWindowSlot2StructurePlanned(t *testing.T) {
	c, _ := newCore(t, "package main\n")
	keys(c, " 2")
	msg, isErr := c.Message()
	if isErr || !strings.Contains(msg, "structure") {
		t.Fatalf("Space 2 message: %q (err=%v)", msg, isErr)
	}
	if len(c.terminals) != 0 {
		t.Fatal("Space 2 opened a tile")
	}
}

func TestToolWindowSlot9WithoutChat(t *testing.T) {
	c, _ := newCore(t, "package main\n")
	keys(c, " 9")
	if msg, isErr := c.Message(); isErr || !strings.Contains(msg, "no chat window") {
		t.Fatalf("Space 9 without a chat: %q (err=%v)", msg, isErr)
	}
}

func TestToolWindowShortcutsSelectKeymap(t *testing.T) {
	c, _ := newCore(t, "package main\n")
	keys(c, ":keys select<CR>")
	if c.km.Name() != "select" {
		t.Fatal("keys not switched")
	}
	keys(c, " 1")
	if !c.projectOpen() || !c.projectFocused() {
		t.Fatal("Space 1 did not open the project tile in the select keymap")
	}
	keys(c, " 1")
	if c.terminalIndex(projectPanelID) >= 0 {
		t.Fatal("Space 1 did not hide the project tile in the select keymap")
	}
	keys(c, " 1")
	if !c.projectOpen() || !c.projectFocused() {
		t.Fatal("Space 1 did not reopen the project tile in the select keymap")
	}
}
