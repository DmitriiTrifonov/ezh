package core

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DmitriiTrifonov/ezh/internal/ui"
)

func TestSearchEverywhereOpensFile(t *testing.T) {
	c, path := newCore(t, "package main\n")
	other := filepath.Join(filepath.Dir(path), "other.go")
	if err := os.WriteFile(other, []byte("package other\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	keys(c, "  oth<CR>")
	if c.palette.kind != 0 || c.doc.Path != other {
		t.Fatalf("search opened %q, palette %v", c.doc.Path, c.palette.kind)
	}
}

func TestFindActionChangesSetting(t *testing.T) {
	c, _ := newCore(t, "one\n")
	keys(c, " a")
	if c.palette.kind != paletteActions {
		t.Fatalf("palette kind %v", c.palette.kind)
	}
	keys(c, "numbers off<CR>")
	if c.cfg.LineNumbers {
		t.Fatal("line numbers are still enabled")
	}
}

func TestContextMenuKeyboardAndMouse(t *testing.T) {
	c, path := newCore(t, "one\n")
	keys(c, "x")
	c.Mouse(Mouse{X: 4, Y: 0, Action: Context})
	if c.palette.kind != paletteContext {
		t.Fatal("right click did not open the context menu")
	}
	keys(c, "<CR>")
	if got := readFile(t, path); got != "ne\n" {
		t.Fatalf("save from context menu %q", got)
	}
	c.Mouse(Mouse{X: 10, Y: 2, Action: Context})
	lines, _ := rows(c)
	if !strings.Contains(strings.Join(lines, "\n"), "Actions") {
		t.Fatalf("context menu frame %q", lines)
	}
	index := -1
	for i, item := range c.palette.items {
		if item.label == "Split Editor Right" {
			index = i
			break
		}
	}
	if index < 0 {
		t.Fatal("the context menu has no Split Editor Right action")
	}
	x, y, _, _ := c.paletteRect()
	c.Mouse(Mouse{X: x + 1, Y: y + 2 + index, Action: Press})
	if !c.splitValid() {
		msg, _ := c.Message()
		t.Fatalf("Split Editor Right was not activated: palette=%v tabs=%d split=%v left=%d right=%d msg=%q", c.palette.kind, len(c.tabs), c.split, c.splitLeft, c.splitRight, msg)
	}
}

func TestFuzzyScoreIsOrdered(t *testing.T) {
	if _, ok := fuzzyScore("abc", "a1b2c3"); !ok {
		t.Fatal("subsequence did not match")
	}
	if _, ok := fuzzyScore("acb", "a1b2c3"); ok {
		t.Fatal("out-of-order query matched")
	}
	exact, _ := fuzzyScore("main", "main.go")
	scattered, _ := fuzzyScore("main", "m/a/i/n.go")
	if exact >= scattered {
		t.Fatalf("exact score %d, scattered %d", exact, scattered)
	}
}

func TestPaletteRenderDoesNotAllocate(t *testing.T) {
	c, _ := newCore(t, "one\n")
	c.openActions()
	keys(c, "save")
	var g ui.Grid
	c.Render(&g)
	if n := testing.AllocsPerRun(50, func() { c.Render(&g) }); n != 0 {
		t.Errorf("%v allocations per frame", n)
	}
}
