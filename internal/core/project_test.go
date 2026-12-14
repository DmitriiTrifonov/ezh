package core

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DmitriiTrifonov/ezh/internal/config"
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

func TestProjectContextMenuCopyRelativePathAndRootMenu(t *testing.T) {
	c, path := newCore(t, "package main\n")
	root := filepath.Dir(path)
	sub := filepath.Join(root, "pkg", "sub")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	nested := filepath.Join(sub, "hello.go")
	if err := os.WriteFile(nested, []byte("package sub\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	c.toggleProject()
	projectSelect(t, c, "pkg")
	c.projectActivate()
	projectSelect(t, c, "sub")
	c.projectActivate()
	index := projectSelect(t, c, "hello.go")
	rows(c)
	x, y, _, h := c.terminalRect(c.terminalIndex(projectPanelID))

	// Right-click on nested file and trigger Copy Relative Path via TerminalKey
	// (the path used by server/api.go when the project tile is focused).
	c.Mouse(Mouse{X: x + 2, Y: y + index, Action: Context})
	if c.palette.kind != paletteProject || c.palette.detail != "pkg/sub/hello.go" {
		t.Fatalf("palette = (kind=%v, detail=%q), want (paletteProject, %q)", c.palette.kind, c.palette.detail, "pkg/sub/hello.go")
	}
	for range 5 {
		if !c.TerminalKey("j") {
			t.Fatal("TerminalKey(j) did not handle paletteProject")
		}
	}
	if !c.TerminalKey("<CR>") {
		t.Fatal("TerminalKey(<CR>) did not handle paletteProject")
	}
	got, ok := c.TakeClipboard()
	if !ok || got != "pkg/sub/hello.go" {
		t.Fatalf("TakeClipboard = (%q, %v), want (%q, true)", got, ok, "pkg/sub/hello.go")
	}
	if reg, ok := c.doc.ed.Registers().Get('+'); !ok || len(reg.Values) != 1 || reg.Values[0] != "pkg/sub/hello.go" {
		t.Fatalf("+ register = (%+v, %v)", reg, ok)
	}

	// Right-click on a directory copies its relative path too.
	dirIdx := projectSelect(t, c, "sub")
	c.Mouse(Mouse{X: x + 2, Y: y + dirIdx, Action: Context})
	for range 4 {
		c.TerminalKey("<Down>")
	}
	c.TerminalKey("<CR>")
	if got, ok := c.TakeClipboard(); !ok || got != "pkg/sub" {
		t.Fatalf("dir clipboard = (%q, %v), want (%q, true)", got, ok, "pkg/sub")
	}

	// Right-click on empty area below entries opens root menu to create files.
	emptyY := y + h - 2
	if emptyY <= y+len(c.project.entries)-1 {
		t.Fatalf("expected empty row below %d entries in height %d", len(c.project.entries), h)
	}
	c.Mouse(Mouse{X: x + 2, Y: emptyY, Action: Context})
	if c.palette.kind != paletteProject || len(c.palette.items) != 2 || c.palette.items[0].label != "New File…" {
		t.Fatalf("root menu = (kind=%v, items=%+v)", c.palette.kind, c.palette.items)
	}
	// Select New File… and type filename via TerminalKey (with project focused).
	c.TerminalKey("<CR>")
	if !c.inCmd || c.cmdPrompt() != "New file: " {
		t.Fatalf("inCmd=%v prompt=%q", c.inCmd, c.cmdPrompt())
	}
	var g ui.Grid
	cur := c.Render(&g)
	if cur.Shape != ui.CursorBar {
		t.Fatalf("cursor while typing project input = %+v, want bar", cur)
	}
	// Extra backspace on empty input must not close or leak project.input.
	c.TerminalKey("<BS>")
	if !c.inCmd || c.project.input != projectInputNewFile {
		t.Fatalf("backspace on empty aborted project input: inCmd=%v input=%v", c.inCmd, c.project.input)
	}
	for _, r := range "root_new.txt" {
		c.TerminalKey(string(r))
	}
	c.TerminalKey("<CR>")
	if _, err := os.Stat(filepath.Join(root, "root_new.txt")); err != nil {
		t.Fatalf("root_new.txt not created: %v", err)
	}
}

func TestRevealInProjectFromEditorContextMenu(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.com/test\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	deepDir := filepath.Join(root, "pkg", "deep")
	if err := os.MkdirAll(deepDir, 0o755); err != nil {
		t.Fatal(err)
	}
	deepFile := filepath.Join(deepDir, "leaf.go")
	if err := os.WriteFile(deepFile, []byte("package deep\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	c, err := New(config.Default().Editor, deepFile)
	if err != nil {
		t.Fatal(err)
	}
	c.Resize(90, 24)

	if c.projectOpen() {
		t.Fatal("expected project tile to start closed")
	}

	// Right-click in the editor area to open the context menu.
	ox, oy, _, _ := c.editorArea()
	c.Mouse(Mouse{X: ox + 4, Y: oy + 1, Action: Context})
	if c.palette.kind != paletteContext {
		t.Fatalf("palette kind = %v, want paletteContext", c.palette.kind)
	}
	index := -1
	for i, item := range c.palette.items {
		if item.label == "Reveal in Project" {
			index = i
			break
		}
	}
	if index < 0 {
		t.Fatalf("Reveal in Project missing from editor context menu: %+v", c.palette.items)
	}

	// Click "Reveal in Project" in the context menu.
	px, py, _, _ := c.paletteRect()
	c.Mouse(Mouse{X: px + 2, Y: py + 2 + index, Action: Press})

	if !c.projectOpen() || !c.projectFocused() {
		t.Fatalf("project tile not opened/focused: open=%v focused=%v", c.projectOpen(), c.projectFocused())
	}
	if c.project.selected < 0 || c.project.selected >= len(c.project.entries) {
		t.Fatalf("invalid project selection %d of %d", c.project.selected, len(c.project.entries))
	}
	if got := c.project.entries[c.project.selected].path; got != deepFile {
		t.Fatalf("selected path = %q, want %q", got, deepFile)
	}

	// Revealing a file outside the project root reports a clear error.
	outside := filepath.Join(t.TempDir(), "other.go")
	if err := os.WriteFile(outside, []byte("package other\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := c.Open(outside); err != nil {
		t.Fatal(err)
	}
	c.FocusEditor()
	keys(c, ":project reveal<CR>")
	if msg, isErr := c.Message(); !isErr || !strings.Contains(msg, "outside the project") {
		t.Fatalf("outside reveal message = (%q, %v), want outside-project error", msg, isErr)
	}
}
