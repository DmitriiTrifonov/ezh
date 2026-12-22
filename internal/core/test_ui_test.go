package core

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/DmitriiTrifonov/ezh/internal/config"
	"github.com/DmitriiTrifonov/ezh/internal/ui"
)

func newTestCore(t *testing.T, name, content string) (*Core, string) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module example.com/test\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := config.Default().Editor
	cfg.ToolStrip = false
	c, err := New(cfg, path)
	if err != nil {
		t.Fatal(err)
	}
	c.Resize(80, 20)
	return c, path
}

func TestGutterPlayButtonRenderAndLeftClick(t *testing.T) {
	src := "package demo\n\nimport \"testing\"\n\nfunc TestAlpha(t *testing.T) {\n\tt.Run(\"sub\", func(t *testing.T) {})\n}\n"
	c, path := newTestCore(t, "demo_test.go", src)

	var g ui.Grid
	c.Render(&g)

	col, ok := c.testGutterCol(c.text())
	if !ok {
		t.Fatal("expected test gutter column for *_test.go")
	}
	// Play buttons on package (line 0), TestAlpha (line 4), and sub (line 5).
	for _, line := range []int{0, 4, 5} {
		cell := g.At(col, line)
		if cell.Ch != '▶' {
			t.Fatalf("line %d col %d = %q, want '▶'", line, col, cell.Ch)
		}
		if cell.Style != c.theme.TestRun {
			t.Fatalf("line %d style = %+v, want TestRun", line, cell.Style)
		}
	}
	// Non-test line has no play button.
	if cell := g.At(col, 2); cell.Ch == '▶' {
		t.Fatalf("import line unexpectedly has play button")
	}

	// Left-click the play button on TestAlpha (line 4).
	c.Mouse(Mouse{X: col, Y: 4, Action: Press})
	req, ok := c.TakeTestRequest()
	if !ok || req.Action != TestRun {
		t.Fatalf("TakeTestRequest = %+v, %v; want TestRun", req, ok)
	}
	if req.Path != path || req.Case.Name != "TestAlpha" {
		t.Fatalf("req = %+v, want TestAlpha for %s", req, path)
	}
	if !c.testOpen() {
		t.Fatal("clicking play did not open the Tests tile")
	}
	if c.testFocused() {
		t.Fatal("clicking play should keep focus in the editor")
	}

	// Running state turns the gutter play button amber.
	c.Render(&g)
	if st := g.At(col, 4).Style; st != c.theme.TestRunning {
		t.Fatalf("running style = %+v, want TestRunning", st)
	}

	// Finishing with PASS updates both TestAlpha and its subtest gutter icon.
	c.TestStarted("test-1", path, req.Case)
	c.TestFinished("test-1", path, "TestAlpha", 0, 120*time.Millisecond,
		"=== RUN   TestAlpha\n=== RUN   TestAlpha/sub\n--- PASS: TestAlpha/sub (0.00s)\n--- PASS: TestAlpha (0.01s)\nPASS\n", "")
	c.Render(&g)
	if st := g.At(col, 4).Style; st != c.theme.TestPass {
		t.Fatalf("passed style = %+v, want TestPass", st)
	}
	if st := g.At(col, 5).Style; st != c.theme.TestPass {
		t.Fatalf("subtest passed style = %+v, want TestPass", st)
	}
}

func TestGutterPlayButtonRightClickCopiesCommand(t *testing.T) {
	src := "package demo\n\nimport \"testing\"\n\nfunc TestCopyMe(t *testing.T) {}\n"
	c, _ := newTestCore(t, "demo_test.go", src)

	col, ok := c.testGutterCol(c.text())
	if !ok {
		t.Fatal("expected test gutter column")
	}
	// Right-click on the play button for TestCopyMe (line 4).
	c.Mouse(Mouse{X: col, Y: 4, Action: Context})
	if c.palette.kind != paletteTest {
		t.Fatalf("palette kind = %v, want paletteTest", c.palette.kind)
	}
	if len(c.palette.items) < 2 {
		t.Fatalf("expected at least 2 menu items, got %+v", c.palette.items)
	}
	if !strings.Contains(c.palette.items[0].label, "Run") || !strings.Contains(strings.ToLower(c.palette.items[1].label), "copy") {
		t.Fatalf("unexpected menu items: %+v", c.palette.items)
	}

	// Click the second menu item ("Copy command for terminal").
	px, py, _, _ := c.paletteRect()
	c.Mouse(Mouse{X: px + 2, Y: py + 2 + 1, Action: Press})
	if c.palette.kind != 0 {
		t.Fatal("menu did not close after clicking Copy")
	}
	got, ok := c.TakeClipboard()
	want := "go test -v -run '^TestCopyMe$' ."
	if !ok || got != want {
		t.Fatalf("TakeClipboard = (%q, %v), want (%q, true)", got, ok, want)
	}
	if msg, isErr := c.Message(); isErr || !strings.Contains(msg, want) {
		t.Fatalf("message = (%q, err=%v), want copied confirmation", msg, isErr)
	}
	// No test should have been started.
	if req, ok := c.TakeTestRequest(); ok {
		t.Fatalf("unexpected test request after Copy: %+v", req)
	}
}

func TestGutterPlayButtonRightClickRunMenuItem(t *testing.T) {
	src := "package demo\n\nimport \"testing\"\n\nfunc TestMenuRun(t *testing.T) {}\n"
	c, _ := newTestCore(t, "demo_test.go", src)

	col, _ := c.testGutterCol(c.text())
	c.Mouse(Mouse{X: col, Y: 4, Action: Context})
	if c.palette.kind != paletteTest {
		t.Fatalf("palette kind = %v, want paletteTest", c.palette.kind)
	}
	// Press Enter on the default item (Run TestMenuRun).
	keys(c, "<CR>")
	req, ok := c.TakeTestRequest()
	if !ok || req.Action != TestRun || req.Case.Name != "TestMenuRun" {
		t.Fatalf("TakeTestRequest = %+v, %v; want TestRun TestMenuRun", req, ok)
	}
}

func TestKeyboardTestCommandsAndTileJump(t *testing.T) {
	src := "package demo\n\nimport \"testing\"\n\nfunc TestJump(t *testing.T) {\n\tt.Fatal(\"boom\")\n}\n"
	c, path := newTestCore(t, "demo_test.go", src)

	// Put cursor inside TestJump (line 6, 1-based).
	keys(c, "6G:test copy<CR>")
	got, ok := c.TakeClipboard()
	if !ok || got != "go test -v -run '^TestJump$' ." {
		t.Fatalf(":test copy clipboard = (%q, %v)", got, ok)
	}

	keys(c, ":test<CR>")
	req, ok := c.TakeTestRequest()
	if !ok || req.Case.Name != "TestJump" {
		t.Fatalf(":test req = %+v, %v", req, ok)
	}
	c.TestStarted("test-1", path, req.Case)
	c.TestFinished("test-1", path, "TestJump", 1, 50*time.Millisecond,
		"=== RUN   TestJump\n    demo_test.go:6: boom\n--- FAIL: TestJump (0.00s)\nFAIL\n", "")

	// Focus the Tests tile, select the failing line, press Enter to jump to line 6.
	keys(c, ":tile test<CR>")
	if !c.testFocused() {
		t.Fatal(":tile test did not focus Tests panel")
	}
	// Move cursor away first by moving in test tile to the demo_test.go:6 line.
	c.test.selected = 2 // 0: "$ go test...", 1: "=== RUN", 2: "demo_test.go:6: boom"
	keys(c, "<CR>")
	if c.testFocused() {
		t.Fatal("Enter on file:line should return focus to editor")
	}
	// Copy command with 'c' inside the Tests tile.
	keys(c, ":tile test<CR>c")
	if got, ok := c.TakeClipboard(); !ok || got != "go test -v -run '^TestJump$' ." {
		t.Fatalf("tile 'c' clipboard = (%q, %v)", got, ok)
	}
	// Rerun with 'r'.
	keys(c, "r")
	if req, ok := c.TakeTestRequest(); !ok || req.Action != TestRun || req.Case.Name != "TestJump" {
		t.Fatalf("tile 'r' req = %+v, %v", req, ok)
	}
}

func TestTestGutterRenderDoesNotAllocate(t *testing.T) {
	src := "package demo\n\nimport \"testing\"\n\nfunc TestAlloc(t *testing.T) {\n\tt.Run(\"sub\", func(t *testing.T) {})\n}\n"
	c, path := newTestCore(t, "demo_test.go", src)
	c.TestStarted("test-1", path, c.doc.tests[1])
	c.TestFinished("test-1", path, "TestAlloc", 0, 10*time.Millisecond, "--- PASS: TestAlloc (0.00s)\nPASS\n", "")

	var g ui.Grid
	c.Render(&g) // warm up buffers
	allocs := testing.AllocsPerRun(50, func() {
		c.Render(&g)
	})
	if allocs != 0 {
		t.Fatalf("Render with test gutter and Tests tile allocated %.1f times/frame, want 0", allocs)
	}
}

func TestShellScriptGutterPlayButton(t *testing.T) {
	src := "#!/usr/bin/env bash\necho hello\n"
	c, path := newTestCore(t, "hello.sh", src)

	var g ui.Grid
	c.Render(&g)

	col, ok := c.testGutterCol(c.text())
	if !ok {
		t.Fatal("testGutterCol = false for shell script")
	}
	if cell := g.At(col, 0); cell.Ch != '▶' {
		t.Fatalf("line 0 col %d = %q, want '▶'", col, cell.Ch)
	}
	if cell := g.At(col, 1); cell.Ch == '▶' {
		t.Fatalf("line 1 should not have a play button")
	}

	// Left-click ▶ on line 1 queues a script run.
	c.Mouse(Mouse{X: col, Y: 0, Action: Press})
	c.Mouse(Mouse{X: col, Y: 0, Action: Release})
	req, ok := c.TakeTestRequest()
	if !ok || req.Action != TestRun || req.Case.Kind != "script" || req.Case.Name != "hello.sh" {
		t.Fatalf("TakeTestRequest = %+v, %v; want script hello.sh", req, ok)
	}
	if req.Case.Shell != "bash hello.sh" {
		t.Fatalf("shell = %q, want %q", req.Case.Shell, "bash hello.sh")
	}

	// Status bar reflects script run completion.
	c.TestStarted("run-1", path, req.Case)
	c.TestFinished("run-1", path, "hello.sh", 0, 5*time.Millisecond, "hello\n", "")
	if !strings.Contains(c.testStatusLine(), "RUN · OK hello.sh") {
		t.Fatalf("status = %q, want RUN · OK hello.sh", c.testStatusLine())
	}
	if mark, st := c.testMark(0); mark != '▶' || st != c.theme.TestPass {
		t.Fatalf("testMark(0) after pass = (%q, %+v), want pass style", mark, st)
	}

	// Right-click ▶ opens menu with Run & Copy command.
	c.Mouse(Mouse{X: col, Y: 0, Action: Context})
	if c.palette.kind != paletteTest || len(c.palette.items) < 2 {
		t.Fatalf("palette = (kind=%v, items=%+v)", c.palette.kind, c.palette.items)
	}
	if c.palette.items[0].label != "▶ Run hello.sh" {
		t.Fatalf("menu item 0 = %q, want %q", c.palette.items[0].label, "▶ Run hello.sh")
	}
}

func TestShellCommand(t *testing.T) {
	c, _ := newTestCore(t, "main.go", "package main\n")

	for _, tc := range []struct {
		input string
		want  string
	}{
		{`:shell "echo hi && pwd"`, `echo hi && pwd`},
		{`:shell 'echo "hello world"'`, `echo "hello world"`},
		{`:shell "echo \"hi\""`, `echo "hi"`},
		{`:shell "a" && "b"`, `"a" && "b"`},
		{`:shell echo "a b"`, `echo "a b"`},
		{`:sh ls -la`, `ls -la`},
	} {
		keys(c, tc.input+"<CR>")
		req, ok := c.TakeTestRequest()
		if !ok || req.Action != TestRun || req.Case.Kind != "script" {
			t.Fatalf("%s: TakeTestRequest = (%+v, %v), want TestRun script", tc.input, req, ok)
		}
		if len(req.Case.Command) != 3 || req.Case.Command[0] != "sh" || req.Case.Command[1] != "-c" || req.Case.Command[2] != tc.want {
			t.Fatalf("%s: Command = %q, want [sh -c %q]", tc.input, req.Case.Command, tc.want)
		}
		if req.Case.Shell != tc.want {
			t.Fatalf("%s: Shell = %q, want %q", tc.input, req.Case.Shell, tc.want)
		}
		if req.Path != "" {
			t.Fatalf("%s: Path = %q, want empty (must not auto-save unrelated file)", tc.input, req.Path)
		}
	}

	// Empty :shell or :shell "" shows usage without queueing a run.
	for _, empty := range []string{":shell<CR>", `:shell ""<CR>`} {
		keys(c, empty)
		if req, ok := c.TakeTestRequest(); ok {
			t.Fatalf("%s unexpectedly queued %+v", empty, req)
		}
		if msg, isErr := c.Message(); !isErr || !strings.Contains(msg, "usage: :shell") {
			t.Fatalf("%s message = (%q, %v), want usage error", empty, msg, isErr)
		}
	}
}

func TestUpdateCommand(t *testing.T) {
	c, _ := newTestCore(t, "main.go", "package main\n")
	for _, tc := range []struct {
		input string
		name  string
		cmd   string
	}{
		{
			input: ":update",
			name:  "update",
			cmd:   "curl -fsSL https://raw.githubusercontent.com/DmitriiTrifonov/ezh/main/install.sh | sh",
		},
		{
			input: ":update go",
			name:  "update (go)",
			cmd:   "go install github.com/DmitriiTrifonov/ezh/cmd/ezh@latest",
		},
		{
			input: ":update go v0.2.1",
			name:  "update (go v0.2.1)",
			cmd:   "go install github.com/DmitriiTrifonov/ezh/cmd/ezh@v0.2.1",
		},
		{
			input: ":update go v0.2.1-rc.1+meta_1",
			name:  "update (go v0.2.1-rc.1+meta_1)",
			cmd:   "go install github.com/DmitriiTrifonov/ezh/cmd/ezh@v0.2.1-rc.1+meta_1",
		},
	} {
		keys(c, tc.input+"<CR>")
		req, ok := c.TakeTestRequest()
		if !ok || req.Action != TestRun || !req.Update || req.Case.Kind != "script" || req.Case.Name != tc.name {
			t.Fatalf("%s: TakeTestRequest = (%+v, %v)", tc.input, req, ok)
		}
		if len(req.Case.Command) != 3 || req.Case.Command[0] != "sh" || req.Case.Command[1] != "-c" || req.Case.Command[2] != tc.cmd {
			t.Fatalf("%s: Command = %q, want [sh -c %q]", tc.input, req.Case.Command, tc.cmd)
		}
		if req.Case.Shell != tc.cmd || req.Path != "" {
			t.Fatalf("%s: Shell = %q, Path = %q", tc.input, req.Case.Shell, req.Path)
		}
	}

	for _, bad := range []string{":update brew", ":update go v0.1.0 extra"} {
		keys(c, bad+"<CR>")
		if req, ok := c.TakeTestRequest(); ok {
			t.Fatalf("%s queued %+v", bad, req)
		}
		if msg, isErr := c.Message(); !isErr || msg != "usage: :update [go [tag]]" {
			t.Fatalf("%s message = (%q, %v)", bad, msg, isErr)
		}
	}

	for _, badTag := range []string{"-flag", "v0.1.0;id", "v0.1.0/main"} {
		keys(c, ":update go "+badTag+"<CR>")
		if req, ok := c.TakeTestRequest(); ok {
			t.Fatalf("invalid tag %q queued %+v", badTag, req)
		}
		if msg, isErr := c.Message(); !isErr || msg != "invalid release tag: "+badTag {
			t.Fatalf("invalid tag %q message = (%q, %v)", badTag, msg, isErr)
		}
	}
}

func TestShellScriptContextMenuRootAndArgs(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.com/demo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	subDir := filepath.Join(root, "scripts")
	if err := os.MkdirAll(subDir, 0o755); err != nil {
		t.Fatal(err)
	}
	scriptPath := filepath.Join(subDir, "build.sh")
	if err := os.WriteFile(scriptPath, []byte("#!/usr/bin/env bash\necho $*\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := config.Default().Editor
	cfg.ToolStrip = false
	c, err := New(cfg, scriptPath)
	if err != nil {
		t.Fatal(err)
	}
	c.Resize(90, 24)

	col, ok := c.testGutterCol(c.text())
	if !ok {
		t.Fatal("testGutterCol = false for nested script")
	}

	// Default left-click runs from the script's own directory.
	c.Mouse(Mouse{X: col, Y: 0, Action: Press})
	c.Mouse(Mouse{X: col, Y: 0, Action: Release})
	req, ok := c.TakeTestRequest()
	if !ok || req.Case.Dir != subDir || req.Case.Shell != "cd scripts && bash build.sh" {
		t.Fatalf("default click req = %+v, %v", req, ok)
	}

	pickMenu := func(label string) {
		t.Helper()
		c.Mouse(Mouse{X: col, Y: 0, Action: Context})
		if c.palette.kind != paletteTest {
			t.Fatalf("palette kind = %v, want paletteTest", c.palette.kind)
		}
		idx := -1
		for i, it := range c.palette.items {
			if it.label == label {
				idx = i
				break
			}
		}
		if idx < 0 {
			t.Fatalf("menu item %q not found in %+v", label, c.palette.items)
		}
		c.palette.selected = idx
		keys(c, "<CR>")
	}

	// Run from project root.
	pickMenu("▶ Run build.sh from project root")
	req, ok = c.TakeTestRequest()
	if !ok || req.Case.Dir != root || req.Case.Shell != "bash scripts/build.sh" {
		t.Fatalf("run from root req = %+v, %v", req, ok)
	}

	// Copy command (project root).
	pickMenu("Copy command (project root)")
	if got, ok := c.TakeClipboard(); !ok || got != "bash scripts/build.sh" {
		t.Fatalf("copy root clipboard = (%q, %v)", got, ok)
	}

	// Run with arguments from script dir.
	pickMenu("▶ Run build.sh with arguments…")
	if !c.inCmd || c.cmdPrompt() != "Args (build.sh): " {
		t.Fatalf("args prompt = (inCmd=%v, prompt=%q)", c.inCmd, c.cmdPrompt())
	}
	keys(c, `--env prod "hello world"<CR>`)
	req, ok = c.TakeTestRequest()
	if !ok || req.Case.Dir != subDir || req.Case.Shell != "cd scripts && bash build.sh --env prod 'hello world'" {
		t.Fatalf("run with args req = %+v, %v", req, ok)
	}

	// Re-opening from root with arguments pre-fills previous args; Ctrl-u replaces them.
	pickMenu("▶ Run build.sh from root with arguments…")
	if !c.inCmd || c.cmdPrompt() != "Args (build.sh · root): " {
		t.Fatalf("root args prompt = (inCmd=%v, prompt=%q)", c.inCmd, c.cmdPrompt())
	}
	if got := string(c.cmd); got != `--env prod "hello world"` {
		t.Fatalf("pre-filled args = %q", got)
	}
	keys(c, `<C-u>--dry<CR>`)
	req, ok = c.TakeTestRequest()
	if !ok || req.Case.Dir != root || req.Case.Shell != "bash scripts/build.sh --dry" {
		t.Fatalf("run from root with args req = %+v, %v", req, ok)
	}
}
