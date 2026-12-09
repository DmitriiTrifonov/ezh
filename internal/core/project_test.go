package core

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DmitriiTrifonov/ezh/internal/git"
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
	if !c.projectOpen() || !c.projectFocused() {
		t.Fatal("Space e did not focus the project tile")
	}
	projectSelect(t, c, "pkg")
	c.projectActivate()
	projectSelect(t, c, "other.go")
	c.projectActivate()
	if c.doc.Path != other || len(c.tabs) != 2 || c.projectFocused() {
		t.Fatalf("opened %q in %d tabs, tile focus %v", c.doc.Path, len(c.tabs), c.projectFocused())
	}
	lines, _ := rows(c)
	joined := strings.Join(lines, "\n")
	if !strings.Contains(joined, "PROJECT") || !strings.Contains(joined, "main.go") {
		t.Fatalf("project layout: %q", lines)
	}
	// From the editor Space e focuses the tile again; q inside it closes it.
	keys(c, " e")
	if !c.projectFocused() {
		t.Fatal("Space e did not focus the project tile")
	}
	keys(c, "q")
	if c.projectOpen() {
		t.Fatal("q did not close the project tile")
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
	x, y, _, _ := c.terminalRect(c.terminalIndex(projectPanelID))
	c.Mouse(Mouse{X: x + 2, Y: y + index, Action: Press})
	if c.doc.Path != other || c.projectFocused() {
		t.Fatalf("mouse opened %q, tile focus %v", c.doc.Path, c.projectFocused())
	}
}

func TestProjectGitStatusColors(t *testing.T) {
	c, path := newCore(t, "one\n")
	root := filepath.Dir(path)
	for _, name := range []string{"new.go", "ignored.go", "pkg/other.go", "vendor/ignored.go"} {
		target := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(target, nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	c.SetGitRepo(root)
	c.showProjectPanel()
	c.SetGitStatus(git.Status{Files: []git.FileStatus{
		{Path: "main.go", Worktree: 'M', Unstaged: true},
		{Path: "new.go", Index: 'A', Staged: true},
		{Path: "ignored.go", Ignored: true},
		{Path: "pkg/other.go", Untracked: true},
		{Path: "vendor/", Ignored: true},
	}})
	projectSelect(t, c, "vendor")
	c.projectActivate()
	for _, test := range []struct {
		name  string
		style ui.Style
	}{
		{"main.go", c.theme.GitModified},
		{"new.go", c.theme.GitAdded},
		{"ignored.go", c.theme.GitIgnored},
		{"pkg", c.theme.GitAdded},
		{"vendor", c.theme.GitIgnored},
	} {
		index := projectSelect(t, c, test.name)
		if got := c.projectEntryStyle(&c.project.entries[index]); got != test.style {
			t.Errorf("%s style = %+v, want %+v", test.name, got, test.style)
		}
	}
}

func TestProjectContextMenuFileOperations(t *testing.T) {
	c, path := newCore(t, "one\n")
	root := filepath.Dir(path)
	other := filepath.Join(root, "other.txt")
	if err := os.WriteFile(other, []byte("two\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	c.toggleProject()
	rows(c)
	index := projectSelect(t, c, "other.txt")
	x, y, _, _ := c.terminalRect(c.terminalIndex(projectPanelID))
	c.Mouse(Mouse{X: x + 2, Y: y + index, Action: Context})
	if c.palette.kind != paletteProject {
		t.Fatal("right click did not open the project menu")
	}
	keys(c, "<Down><CR>") // New File
	keys(c, "created.txt<CR>")
	if c.doc.Path != filepath.Join(root, "created.txt") || c.projectFocused() {
		t.Fatalf("new file opened %q, project focus %v", c.doc.Path, c.projectFocused())
	}
	if got := readFile(t, c.doc.Path); got != "" {
		t.Fatalf("new file contents %q", got)
	}

	keys(c, " e")
	projectSelect(t, c, "other.txt")
	c.openProjectContext(2, 2)
	keys(c, "<Down><Down><Down><CR>") // Rename
	keys(c, "<C-u>renamed.txt<CR>")
	if _, err := os.Stat(filepath.Join(root, "renamed.txt")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(other); !os.IsNotExist(err) {
		t.Fatalf("old path still exists: %v", err)
	}

	projectSelect(t, c, "renamed.txt")
	c.openProjectContext(2, 2)
	keys(c, "<Down><Down><Down><Down><CR>") // Delete opens confirmation
	if c.palette.kind != paletteProjectDelete {
		t.Fatal("delete did not ask for confirmation")
	}
	keys(c, "<Up><CR>")
	if _, err := os.Stat(filepath.Join(root, "renamed.txt")); !os.IsNotExist(err) {
		t.Fatalf("deleted path still exists: %v", err)
	}
}

func TestProjectContextMenuCreatesDirectory(t *testing.T) {
	c, path := newCore(t, "one\n")
	root := filepath.Dir(path)
	c.toggleProject()
	projectSelect(t, c, "main.go")
	c.openProjectContext(2, 2)
	keys(c, "<Down><Down><CR>")
	keys(c, "pkg<CR>")
	info, err := os.Stat(filepath.Join(root, "pkg"))
	if err != nil || !info.IsDir() {
		t.Fatalf("new directory: info=%v err=%v", info, err)
	}
}

func TestTileCommandOpensAndClosesProject(t *testing.T) {
	c, _ := newCore(t, "hello\n")
	keys(c, ":tile project<CR>")
	if !c.projectOpen() || !c.projectFocused() {
		t.Fatal(":tile project did not open the project tile")
	}
	c.FocusEditor()
	keys(c, ":tile close project<CR>")
	if c.projectOpen() {
		t.Fatal(":tile close project did not close the tile")
	}
	keys(c, ":tile project right<CR>")
	if !c.projectOpen() || c.tileSides[panelProject] != "right" {
		t.Fatalf(":tile project right: open=%v side=%q", c.projectOpen(), c.tileSides[panelProject])
	}
}

func TestProjectCollapsedChipReopens(t *testing.T) {
	c, _ := newCore(t, "hello\n")
	c.showProjectPanel()
	c.FocusEditor()
	c.collapseTerminal(projectPanelID)
	var g ui.Grid
	c.Render(&g)
	if len(c.collapsedHits) != 1 || c.collapsedHits[0].id != projectPanelID {
		t.Fatalf("collapsed hits = %#v", c.collapsedHits)
	}
	hit := c.collapsedHits[0]
	c.Mouse(Mouse{X: hit.start, Y: c.h - 2, Action: Press})
	if !c.projectOpen() || !c.projectFocused() {
		t.Fatal("clicking the collapsed project chip did not reopen it")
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
	c.FocusEditor()
	var g ui.Grid
	c.Render(&g)
	if n := testing.AllocsPerRun(50, func() { c.Render(&g) }); n != 0 {
		t.Errorf("%v allocations per frame", n)
	}
}
