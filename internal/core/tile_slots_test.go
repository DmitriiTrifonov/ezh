package core

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DmitriiTrifonov/ezh/internal/config"
)

func newSelectKeysCore(t *testing.T) *Core {
	t.Helper()
	path := filepath.Join(t.TempDir(), "main.go")
	if err := os.WriteFile(path, []byte("package main\n"), 0o640); err != nil {
		t.Fatal(err)
	}
	cfg := config.Default().Editor
	cfg.Keys = "select"
	cfg.ToolStrip = false
	c, err := New(cfg, path)
	if err != nil {
		t.Fatal(err)
	}
	c.Resize(40, 10)
	return c
}

func gitRepoDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	cmd := exec.Command("git", "init", "-q")
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git init: %v: %s", err, out)
	}
	return dir
}

// TestTileSlotDigitsToggle checks that Space 1..9 opens a hidden tile,
// focuses an open one and collapses a focused one.
func TestTileSlotDigitsToggle(t *testing.T) {
	c, _ := newCore(t, "package main\n")
	c.git.root = gitRepoDir(t)

	// Slot 1: project tree.
	keys(c, " 1")
	if !c.projectOpen() || !c.projectFocused() {
		t.Fatal("Space 1 did not open and focus the project tile")
	}
	keys(c, " 1")
	if c.projectOpen() {
		t.Fatal("Space 1 did not collapse the focused project tile")
	}

	// Slot 3: problems.
	keys(c, " 3")
	if !c.problemsOpen() || c.terminal.id != problemsPanelID {
		t.Fatal("Space 3 did not open and focus the problems tile")
	}
	keys(c, " 3")
	if c.problemsOpen() {
		t.Fatal("Space 3 did not collapse the focused problems tile")
	}

	// Slot 4: git log.
	keys(c, " 4")
	if !c.gitOpen() || c.terminal.id != gitPanelID {
		t.Fatal("Space 4 did not open and focus the git tile")
	}
	keys(c, " 4")
	if c.gitOpen() {
		t.Fatal("Space 4 did not collapse the focused git tile")
	}

	// Slot 5: commit. The commit tile uses Space to toggle staging, so it
	// closes with Esc instead of the second Space 5.
	keys(c, " 5")
	if !c.commitOpen() || c.terminal.id != commitPanelID {
		t.Fatal("Space 5 did not open and focus the commit tile")
	}
	keys(c, "<Esc>")
	if c.commitOpen() {
		t.Fatal("Esc did not close the commit tile")
	}

	// Slot 6: debug. The debug tile keeps its own Space/q binding that
	// collapses it, so q collapses the focused tile here.
	keys(c, " 6")
	if !c.debugOpen() || c.terminal.id != debugPanelID {
		t.Fatal("Space 6 did not open and focus the debug tile")
	}
	c.Key("q")
	if c.debugOpen() {
		t.Fatal("q did not collapse the focused debug tile")
	}

	// Slot 7: tests.
	keys(c, " 7")
	if !c.testOpen() || !c.testFocused() {
		t.Fatal("Space 7 did not open and focus the tests tile")
	}
	keys(c, " 7")
	if c.testOpen() {
		t.Fatal("Space 7 did not collapse the focused tests tile")
	}

	// Slot 8: database.
	keys(c, " 8")
	if !c.dbOpen() || c.terminal.id != dbPanelID {
		t.Fatal("Space 8 did not open and focus the database tile")
	}
	keys(c, " 8")
	if c.dbOpen() {
		t.Fatal("Space 8 did not collapse the focused database tile")
	}

	// Slots 2 and 9 degrade gracefully: no Structure tile yet, no chat running.
	keys(c, " 2")
	if !strings.Contains(c.msg, "Structure") {
		t.Fatalf("Space 2 message = %q", c.msg)
	}
	keys(c, " 9")
	if !strings.Contains(c.msg, "no agent chat") {
		t.Fatalf("Space 9 message = %q", c.msg)
	}
}

// TestTileSlotDigitsRefocusHidden checks the IntelliJ cycle across tiles:
// a tile that is open but not focused focuses again instead of reopening.
func TestTileSlotDigitsRefocusHidden(t *testing.T) {
	c, _ := newCore(t, "package main\n")
	keys(c, " 1")
	keys(c, " 3")
	if c.terminal.id != problemsPanelID {
		t.Fatalf("Space 3 focus = %q, want problems", c.terminal.id)
	}
	keys(c, " 1")
	if !c.projectOpen() || !c.projectFocused() {
		t.Fatal("Space 1 did not focus the open project tile")
	}
	if !c.problemsOpen() {
		t.Fatal("focusing the project tile hid the problems tile")
	}
	keys(c, " 1")
	if c.projectOpen() {
		t.Fatal("Space 1 did not collapse the focused project tile")
	}
	if !c.problemsOpen() {
		t.Fatal("collapsing the project tile hid the problems tile")
	}
}

// TestTileSlotDigitsSelectKeymap checks the same behavior under the select
// keymap.
func TestTileSlotDigitsSelectKeymap(t *testing.T) {
	c := newSelectKeysCore(t)
	keys(c, " 1")
	if !c.projectOpen() || !c.projectFocused() {
		t.Fatal("Space 1 did not open and focus the project tile under select keys")
	}
	keys(c, " 3")
	if c.terminal.id != problemsPanelID {
		t.Fatal("Space 3 did not focus the problems tile under select keys")
	}
	keys(c, " 1")
	if !c.projectOpen() || !c.projectFocused() {
		t.Fatal("Space 1 did not focus the project tile under select keys")
	}
	keys(c, " 1")
	if c.projectOpen() {
		t.Fatal("Space 1 did not collapse the project tile under select keys")
	}
}

// TestTileSlotDigitsFromFocusedTile checks that Space arms the leader while
// a component tile is focused, so the digits keep working from inside it.
func TestTileSlotDigitsFromFocusedTile(t *testing.T) {
	c, _ := newCore(t, "package main\n")
	c.git.root = gitRepoDir(t)
	keys(c, " 1")
	if !c.projectFocused() {
		t.Fatal("project tile is not focused")
	}
	// Space inside the project tile arms the leader; 3 opens problems.
	keys(c, " 3")
	if c.terminal.id != problemsPanelID {
		t.Fatalf("focus after Space 3 inside the project tile = %q, want problems", c.terminal.id)
	}
	// Digits keep their in-tile meaning elsewhere: the git tile uses 1/2.
	keys(c, " 4")
	if c.terminal.id != gitPanelID {
		t.Fatalf("focus after Space 4 = %q, want git", c.terminal.id)
	}
}
