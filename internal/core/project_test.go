package core

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DmitriiTrifonov/ezh/internal/ui"
)

func projectSelect(t *testing.T, c *Core, name string) int {
	t.Helper()
	for i, entry := range c.project.entries {
		if entry.name == name {
			c.project.selected = i
			return i
		}
	}
	t.Fatalf("project entry %q not found: %+v", name, c.project.entries)
	return -1
}

func TestProjectTreeOpensFilesAndDirectories(t *testing.T) {
	c, path := newCore(t, "package main\n")
	dir := filepath.Dir(path)
	if err := os.Mkdir(filepath.Join(dir, "pkg"), 0o755); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(dir, "pkg", "other.go")
	if err := os.WriteFile(other, []byte("package pkg\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	keys(c, " e")
	if !c.project.visible || !c.project.focused {
		t.Fatal("Space e did not focus the project tree")
	}
	projectSelect(t, c, "pkg")
	c.projectActivate()
	projectSelect(t, c, "other.go")
	c.projectActivate()
	if c.doc.Path != other || len(c.tabs) != 2 || c.project.focused {
		t.Fatalf("opened %q in %d tabs, tree focus %v", c.doc.Path, len(c.tabs), c.project.focused)
	}
	lines, _ := rows(c)
	if !strings.Contains(lines[0], "Project") || !strings.Contains(strings.Join(lines, "\n"), "main.go") {
		t.Fatalf("project layout: %q", lines)
	}
	keys(c, " e")
	keys(c, " e")
	if c.project.visible {
		t.Fatal("Space e did not close the focused tree")
	}
}

func TestProjectMouse(t *testing.T) {
	c, path := newCore(t, "one\n")
	other := filepath.Join(filepath.Dir(path), "other.txt")
	if err := os.WriteFile(other, []byte("two\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	c.toggleProject()
	rows(c)
	index := projectSelect(t, c, "other.txt")
	c.project.top = 0
	c.Mouse(Mouse{X: 2, Y: index + 1, Action: Press})
	if c.doc.Path != other || c.project.focused {
		t.Fatalf("mouse opened %q, tree focus %v", c.doc.Path, c.project.focused)
	}
}

func TestComplexLayoutRenderDoesNotAllocate(t *testing.T) {
	c, path := newCore(t, "package main\n")
	other := filepath.Join(filepath.Dir(path), "other.go")
	if err := os.WriteFile(other, []byte("package other\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := c.Open(other); err != nil {
		t.Fatal(err)
	}
	c.toggleProject()
	c.project.focused = false
	var g ui.Grid
	c.Render(&g)
	if n := testing.AllocsPerRun(50, func() { c.Render(&g) }); n != 0 {
		t.Errorf("%v allocations per frame", n)
	}
}
