package core

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DmitriiTrifonov/ezh/internal/ui"
)

func TestSplitFocusEditingAndResize(t *testing.T) {
	c, first := newCore(t, "one\ntwo\n")
	c.Resize(80, 14)
	second := filepath.Join(filepath.Dir(first), "second.txt")
	if err := os.WriteFile(second, []byte("second\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	keys(c, ":vsplit "+second+"<CR>")
	if !c.splitValid() || c.doc.Path != second {
		t.Fatalf("split %+v, active %q", c.split, c.doc.Path)
	}
	lines, _ := rows(c)
	joined := strings.Join(lines, "\n")
	if !strings.Contains(joined, "one") || !strings.Contains(joined, "second") {
		t.Fatalf("split frame: %q", joined)
	}
	keys(c, "j")
	if head(c) != 0 {
		t.Fatalf("second file cursor %d", head(c))
	}
	keys(c, "<C-w>h")
	if c.doc.Path != first {
		t.Fatalf("left focus %q", c.doc.Path)
	}
	keys(c, "A!<Esc>")
	if text(c) != "one!\ntwo\n" {
		t.Fatalf("left edit %q", text(c))
	}
	leftX, _, rightX, _, _ := c.splitRects()
	c.Mouse(Mouse{X: rightX - 1, Y: 3, Action: Press})
	c.Mouse(Mouse{X: leftX + 12, Y: 3, Action: Drag})
	c.Mouse(Mouse{X: leftX + 12, Y: 3, Action: Release})
	if c.splitWidth != 12 {
		t.Fatalf("split width %d", c.splitWidth)
	}
	c.Mouse(Mouse{X: rightX + 2, Y: 1, Action: Press})
	if c.doc.Path != second {
		t.Fatalf("mouse focus %q", c.doc.Path)
	}
}

func TestSplitSameBufferIsNotDuplicated(t *testing.T) {
	c, _ := newCore(t, "one\n")
	if err := c.openSplit(""); err != nil {
		t.Fatal(err)
	}
	if got := len(c.Buffers()); got != 1 {
		t.Fatalf("buffers in same-file split: %d", got)
	}
	if got := len(c.WatchPaths()); got != 1 {
		t.Fatalf("watches in same-file split: %d", got)
	}
	keys(c, "A!<Esc>")
	keys(c, "<C-w>h")
	if text(c) != "one!\n" {
		t.Fatalf("shared text %q", text(c))
	}
	c.closeSplit()
	if c.splitValid() {
		t.Fatal("split did not close")
	}
}

func TestSplitRenderDoesNotAllocate(t *testing.T) {
	c, _ := newCore(t, "one\n")
	if err := c.openSplit(""); err != nil {
		t.Fatal(err)
	}
	var g ui.Grid
	c.Render(&g)
	if n := testing.AllocsPerRun(50, func() { c.Render(&g) }); n != 0 {
		t.Errorf("%v allocations per frame", n)
	}
}
