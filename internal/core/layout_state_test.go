package core

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/DmitriiTrifonov/ezh/internal/config"
)

func TestLayoutRoundTrip(t *testing.T) {
	c, first := newCore(t, "one\n")
	second := filepath.Join(filepath.Dir(first), "second.txt")
	if err := os.WriteFile(second, []byte("two\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := c.Open(second); err != nil {
		t.Fatal(err)
	}
	if err := c.Open(first); err != nil { // make the first file active again
		t.Fatal(err)
	}
	if err := c.SetTerminalDirection("bottom"); err != nil {
		t.Fatal(err)
	}
	c.showProjectPanel()
	c.FocusEditor()

	l := c.Layout()
	if len(l.Tabs) != 2 || l.Tabs[0] != first || l.Tabs[1] != second {
		t.Fatalf("tabs = %#v", l.Tabs)
	}
	if l.Active != first || l.Direction != "bottom" || len(l.Tiles) != 1 || l.Tiles[0] != "project" {
		t.Fatalf("layout = %+v", l)
	}

	// A fresh core with the same initial file restores the workspace.
	c2, err := New(config.Default().Editor, first)
	if err != nil {
		t.Fatal(err)
	}
	c2.ApplyLayout(l)
	if len(c2.tabs) != 2 || c2.doc.Path != first {
		t.Fatalf("restored tabs %d, active %q", len(c2.tabs), c2.doc.Path)
	}
	if c2.terminalDirection != "bottom" || !c2.projectOpen() || c2.projectFocused() {
		t.Fatalf("restored layout: direction=%q project=%v focused=%v", c2.terminalDirection, c2.projectOpen(), c2.projectFocused())
	}
	if l2 := c2.Layout(); len(l2.Tiles) != 1 || l2.Tiles[0] != "project" {
		t.Fatalf("restored tiles = %#v", l2.Tiles)
	}
}

func TestApplyLayoutDropsEmptyScratchTab(t *testing.T) {
	_, first := newCore(t, "one\n")
	c, err := New(config.Default().Editor, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(c.tabs) != 1 || c.tabs[0].doc.Path != "" {
		t.Fatalf("expected one scratch tab, got %d", len(c.tabs))
	}
	c.ApplyLayout(Layout{Tabs: []string{first}})
	if len(c.tabs) != 1 || c.doc.Path != first {
		t.Fatalf("restored tabs %d, active %q", len(c.tabs), c.doc.Path)
	}
}

func TestApplyLayoutSkipsMissingFiles(t *testing.T) {
	_, first := newCore(t, "one\n")
	c, err := New(config.Default().Editor, first)
	if err != nil {
		t.Fatal(err)
	}
	c.ApplyLayout(Layout{Tabs: []string{filepath.Join(filepath.Dir(first), "gone.txt")}})
	if len(c.tabs) != 1 || c.doc.Path != first {
		t.Fatalf("missing file was reopened: %d tabs, active %q", len(c.tabs), c.doc.Path)
	}
}
