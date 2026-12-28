package core

import (
	"strings"
	"testing"

	"github.com/DmitriiTrifonov/ezh/internal/git"
)

// cycleTile checks Space <digit>: hidden opens and focuses, a second press
// from the editor focuses a visible tile, and Space+digit from the focused
// tile hides it (only for kinds with the tileLeader shortcut).
func cycleTile(t *testing.T, c *Core, digit, id string, tileLeader bool) {
	t.Helper()
	if c.terminalIndex(id) >= 0 {
		t.Fatalf("tile %s already visible before Space %s", id, digit)
	}
	keys(c, " "+digit)
	if c.terminalIndex(id) < 0 || c.terminal.id != id {
		t.Fatalf("Space %s: tile %s not focused (visible=%v focused=%q)", digit, id, c.terminalIndex(id) >= 0, c.terminal.id)
	}
	if tileLeader {
		keys(c, "<Esc>")
	} else {
		// git/commit/db handle Esc by closing the tile; return focus only.
		c.FocusEditor()
	}
	if c.terminal.id != "" || c.terminalIndex(id) < 0 {
		t.Fatalf("Esc: tile %s should stay visible and unfocused", id)
	}
	keys(c, " "+digit)
	if c.terminal.id != id {
		t.Fatalf("second Space %s: tile %s not focused (focused=%q)", digit, id, c.terminal.id)
	}
	if tileLeader {
		keys(c, " "+digit)
	} else {
		c.toggleTileShortcut(digit)
	}
	if c.terminalIndex(id) >= 0 {
		t.Fatalf("third Space %s: tile %s still visible", digit, id)
	}
}

func TestTileShortcutsProjectProblemsDebugTest(t *testing.T) {
	for _, tc := range []struct{ digit, id string }{
		{"1", projectPanelID}, {"3", problemsPanelID}, {"6", debugPanelID}, {"7", testPanelID},
	} {
		t.Run(tc.digit, func(t *testing.T) {
			c, _ := newCore(t, "package main\n")
			cycleTile(t, c, tc.digit, tc.id, true)
		})
	}
}

func TestTileShortcutsGitCommitDB(t *testing.T) {
	for _, tc := range []struct{ digit, id string }{
		{"4", gitPanelID}, {"5", commitPanelID}, {"8", dbPanelID},
	} {
		t.Run(tc.digit, func(t *testing.T) {
			c, _ := newCore(t, "package main\n")
			if tc.id == gitPanelID || tc.id == commitPanelID {
				setTestGit(t, c, git.Status{Branch: "main"}, nil, nil)
			}
			cycleTile(t, c, tc.digit, tc.id, false)
		})
	}
}

func TestTileShortcutStructureUnimplemented(t *testing.T) {
	c, _ := newCore(t, "package main\n")
	keys(c, " 2")
	if len(c.terminals) != 0 || c.terminal.id != "" {
		t.Fatalf("Space 2 opened a tile: terminals=%v focused=%q", c.terminals, c.terminal.id)
	}
	if !strings.Contains(c.msg, "structure") {
		t.Fatalf("Space 2 message = %q, want structure notice", c.msg)
	}
}

func TestTileShortcutAgentWithoutAgent(t *testing.T) {
	c, _ := newCore(t, "package main\n")
	keys(c, " 9")
	if len(c.terminals) != 0 || c.terminal.id != "" {
		t.Fatalf("Space 9 opened a tile with no agent")
	}
	if !strings.Contains(c.msg, "no agent") {
		t.Fatalf("Space 9 message = %q, want no-agent notice", c.msg)
	}
}

func TestTileShortcutsSelectKeymap(t *testing.T) {
	c, _ := newCore(t, "package main\n")
	keys(c, ":keys select<CR>")
	cycleTile(t, c, "1", projectPanelID, true)
	cycleTile(t, c, "3", problemsPanelID, true)
}

func TestTileShortcutInQuickHelpAndActions(t *testing.T) {
	c, _ := newCore(t, "one\n")
	c.Resize(80, 30)
	c.Key("<F1>")
	lines, _ := rows(c)
	if !strings.Contains(strings.Join(lines, "\n"), "Space 1..9") {
		t.Fatal("quick help does not mention Space 1..9")
	}
	keys(c, "<Esc>")
	c.openActions()
	for _, action := range c.palette.all {
		if action.command == "project" && !strings.Contains(action.detail, "Space 1") {
			t.Fatalf("Find Action project detail = %q, want Space 1", action.detail)
		}
		if action.command == "problems" && !strings.Contains(action.detail, "Space 3") {
			t.Fatalf("Find Action problems detail = %q, want Space 3", action.detail)
		}
	}
}
