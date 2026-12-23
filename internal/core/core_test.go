package core

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/DmitriiTrifonov/ezh/internal/config"
	"github.com/DmitriiTrifonov/ezh/internal/term"
	"github.com/DmitriiTrifonov/ezh/internal/ui"
	"github.com/DmitriiTrifonov/ezh/internal/vim"
)

func newCore(t *testing.T, content string) (*Core, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "main.go")
	if err := os.WriteFile(path, []byte(content), 0o640); err != nil {
		t.Fatal(err)
	}
	cfg := config.Default().Editor
	cfg.ToolStrip = false
	cfg.MouseScroll = "cursor"
	c, err := New(cfg, path)
	if err != nil {
		t.Fatal(err)
	}
	c.Resize(40, 10)
	return c, path
}

func keys(c *Core, s string) {
	for _, k := range vim.Keys(s) {
		c.Key(k)
	}
}

func text(c *Core) string { return c.doc.ed.Text().String() }

func head(c *Core) int { return c.primary().Head }

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func rows(c *Core) ([]string, ui.Cursor) {
	var g ui.Grid
	cur := c.Render(&g)
	out := make([]string, g.H)
	for y := range g.H {
		var b strings.Builder
		for x := range g.W {
			if ch := g.At(x, y).Ch; ch != 0 {
				b.WriteRune(ch)
			}
		}
		out[y] = strings.TrimRight(b.String(), " ")
	}
	return out, cur
}

func TestSetMouseCapture(t *testing.T) {
	c, _ := newCore(t, "hello\n")
	if !c.MouseCapture() {
		t.Fatal("mouse capture is off by default")
	}
	keys(c, ":set mouse=off<CR>")
	if c.MouseCapture() {
		t.Fatal(":set mouse=off did not release the mouse")
	}
	keys(c, ":set mouse=on<CR>")
	if !c.MouseCapture() {
		t.Fatal(":set mouse=on did not capture the mouse")
	}
}

func TestEditSaveQuit(t *testing.T) {
	c, path := newCore(t, "package main\n")
	keys(c, "Afoo<Esc>")
	if !c.doc.Dirty() {
		t.Fatal("not dirty after an edit")
	}
	keys(c, ":q<CR>")
	if c.Quit() {
		t.Fatal("quit with unsaved changes")
	}
	if msg, isErr := c.Message(); !isErr || !strings.Contains(msg, "unsaved") {
		t.Fatalf("message %q", msg)
	}
	keys(c, ":w<CR>")
	if got := readFile(t, path); got != "package mainfoo\n" {
		t.Fatalf("file %q", got)
	}
	if fi, _ := os.Stat(path); fi.Mode().Perm() != 0o640 {
		t.Errorf("mode %v after save", fi.Mode().Perm())
	}
	if c.doc.Dirty() {
		t.Fatal("dirty after save")
	}
	keys(c, ":q<CR>")
	if !c.Quit() {
		t.Fatal("did not quit")
	}
}

func TestCtrlSAndForceQuit(t *testing.T) {
	c, path := newCore(t, "a\n")
	keys(c, "x<C-s>")
	if got := readFile(t, path); got != "\n" {
		t.Fatalf("file %q", got)
	}
	keys(c, "ib<Esc>:q!<CR>")
	if !c.Quit() || readFile(t, path) != "\n" {
		t.Fatal(":q! should quit without saving")
	}
}

func TestWriteAs(t *testing.T) {
	c, err := New(config.Default().Editor, "")
	if err != nil {
		t.Fatal(err)
	}
	keys(c, "ihi<Esc>:w<CR>")
	if msg, isErr := c.Message(); !isErr || !strings.Contains(msg, "no file name") {
		t.Fatalf("message %q", msg)
	}
	path := filepath.Join(t.TempDir(), "new.txt")
	keys(c, ":w "+path+"<CR>")
	if readFile(t, path) != "hi" || c.WatchPath() != path {
		t.Fatalf("not written as %s", path)
	}
}

func TestReloadClean(t *testing.T) {
	c, path := newCore(t, "one\ntwo\nthree\n")
	keys(c, "jjl") // cursor on the second char of "three"
	before := head(c)
	os.WriteFile(path, []byte("ONE!\ntwo\nthree\n"), 0o644)
	c.DiskChanged()
	if text(c) != "ONE!\ntwo\nthree\n" {
		t.Fatalf("text %q", text(c))
	}
	if head(c) != before+1 {
		t.Errorf("cursor %d, want it to follow the edit above it to %d", head(c), before+1)
	}
	if c.doc.Dirty() {
		t.Error("dirty after reload")
	}
	if msg, _ := c.Message(); !strings.Contains(msg, "reloaded") {
		t.Errorf("message %q", msg)
	}
	keys(c, "u")
	if text(c) != "one\ntwo\nthree\n" || !c.doc.Dirty() {
		t.Errorf("undo of reload: %q dirty=%v", text(c), c.doc.Dirty())
	}
}

func TestOwnSaveIsNotAChange(t *testing.T) {
	c, _ := newCore(t, "a\n")
	keys(c, "ib<Esc>:w<CR>")
	c.DiskChanged() // the watcher sees our own write
	if msg, isErr := c.Message(); isErr || strings.Contains(msg, "reloaded") {
		t.Fatalf("message %q", msg)
	}
	if c.doc.Dirty() {
		t.Fatal("dirty")
	}
}

func TestReloadConflict(t *testing.T) {
	c, path := newCore(t, "a\n")
	keys(c, "imine <Esc>")
	os.WriteFile(path, []byte("theirs\n"), 0o644)
	c.DiskChanged()
	if text(c) != "mine a\n" || !c.doc.conflict {
		t.Fatalf("unsaved edits lost: %q conflict=%v", text(c), c.doc.conflict)
	}
	c.Resize(80, 10)
	if lines, _ := rows(c); !strings.Contains(lines[8], "main.go [+] [changed on disk]") || !strings.Contains(lines[8], " …") {
		t.Errorf("status %q", lines[8])
	}
	keys(c, ":w<CR>")
	if readFile(t, path) != "theirs\n" {
		t.Fatal(":w overwrote a file changed on disk")
	}
	keys(c, ":w!<CR>")
	if readFile(t, path) != "mine a\n" || c.doc.conflict {
		t.Fatal(":w! did not write")
	}

	os.WriteFile(path, []byte("theirs again\n"), 0o644)
	keys(c, "x")
	c.DiskChanged()
	keys(c, ":e!<CR>")
	if text(c) != "theirs again\n" || c.doc.Dirty() {
		t.Fatalf(":e! got %q", text(c))
	}
}

func TestDeletedOnDisk(t *testing.T) {
	c, path := newCore(t, "a\n")
	os.Remove(path)
	c.DiskChanged()
	if !c.doc.Dirty() {
		t.Fatal("a deleted file must count as unsaved")
	}
	keys(c, ":w<CR>")
	if readFile(t, path) != "a\n" {
		t.Fatal(":w did not recreate the file")
	}
}

func TestSaveThroughSymlink(t *testing.T) {
	dir := t.TempDir()
	real := filepath.Join(dir, "real.txt")
	link := filepath.Join(dir, "link.txt")
	os.WriteFile(real, []byte("x"), 0o600)
	if err := os.Symlink(real, link); err != nil {
		t.Skip(err)
	}
	c, err := New(config.Default().Editor, link)
	if err != nil {
		t.Fatal(err)
	}
	keys(c, "ry:w<CR>")
	if fi, _ := os.Lstat(link); fi.Mode()&os.ModeSymlink == 0 {
		t.Fatal("the symlink was replaced by a file")
	}
	if readFile(t, real) != "y" {
		t.Fatal("target not written")
	}
	if fi, _ := os.Stat(real); fi.Mode().Perm() != 0o600 {
		t.Errorf("mode %v", fi.Mode().Perm())
	}
	if ents, _ := os.ReadDir(dir); len(ents) != 2 {
		t.Errorf("temporary file left behind: %v", ents)
	}
}

func TestOpenErrors(t *testing.T) {
	if _, err := New(config.Default().Editor, t.TempDir()); err == nil || !strings.Contains(err.Error(), "directory") {
		t.Fatalf("directory: %v", err)
	}
	c, err := New(config.Default().Editor, filepath.Join(t.TempDir(), "fresh.go"))
	if err != nil {
		t.Fatal(err)
	}
	if msg, _ := c.Message(); !strings.Contains(msg, "new file") {
		t.Fatalf("message %q", msg)
	}
}

func TestRender(t *testing.T) {
	c, _ := newCore(t, "package main\n\tfunc x() {}\n")
	lines, cur := rows(c)
	want := []string{"  1 package main", "  2     func x() {}", "~", "~"}
	for i, w := range want {
		if lines[i] != w {
			t.Errorf("row %d = %q, want %q", i, lines[i], w)
		}
	}
	if !strings.Contains(lines[8], "NORMAL") || !strings.Contains(lines[8], "main.go") || !strings.Contains(lines[8], "1:1") {
		t.Errorf("status %q", lines[8])
	}
	if cur != (ui.Cursor{X: 4, Y: 0, Shape: ui.CursorBlock}) {
		t.Errorf("cursor %+v", cur)
	}
	keys(c, "jA")
	_, cur = rows(c)
	if cur != (ui.Cursor{X: 4 + 4 + 11, Y: 1, Shape: ui.CursorBar}) {
		t.Errorf("insert cursor %+v", cur)
	}
	keys(c, "<Esc>:w")
	lines, cur = rows(c)
	if lines[9] != ":w" || cur.Y != 9 || cur.X != 2 {
		t.Errorf("command line %q, cursor %+v", lines[9], cur)
	}
}

func TestRenderWideAndScroll(t *testing.T) {
	var b strings.Builder
	for i := range 100 {
		b.WriteString("строка 世界 ")
		b.WriteString(strings.Repeat("x", i%5))
		b.WriteByte('\n')
	}
	c, _ := newCore(t, b.String())
	keys(c, "50G")
	lines, cur := rows(c)
	if cur.Y < 3 || cur.Y > 4 || !strings.HasPrefix(lines[cur.Y], " 50 строка 世界") {
		t.Errorf("cursor %+v row %q", cur, lines[cur.Y])
	}
	keys(c, "$")
	_, cur = rows(c)
	if cur.X != 4+7+4+1+3 { // "строка " 世界 " " xxx, then the last x
		t.Errorf("cursor after wide chars at x=%d", cur.X)
	}
}

func TestRenderDoesNotAllocate(t *testing.T) {
	var b strings.Builder
	for range 50 {
		b.WriteString("func f(a, b int) string { return \"x\" // y\n")
	}
	c, _ := newCore(t, b.String())
	keys(c, "jllvjj") // a mid-line cursor exercises the column path
	var g ui.Grid
	c.Render(&g)
	if n := testing.AllocsPerRun(50, func() { c.Render(&g) }); n != 0 {
		t.Errorf("%v allocations per frame", n)
	}
}

func TestMouse(t *testing.T) {
	c, _ := newCore(t, "one two\n\tthree\n")
	clock := time.Unix(0, 0)
	c.now = func() time.Time { return clock }
	tick := func() { clock = clock.Add(time.Second) }

	c.Mouse(Mouse{X: 4 + 5, Y: 0, Action: Press}) // on "w" of two
	c.Mouse(Mouse{X: 4 + 5, Y: 0, Action: Release})
	if head(c) != 5 {
		t.Fatalf("click: head %d", head(c))
	}
	tick()
	c.Mouse(Mouse{X: 4 + 4, Y: 1, Action: Press}) // after the 4-cell tab, on "t"
	if head(c) != 9 {
		t.Fatalf("click after tab: head %d", head(c))
	}
	c.Mouse(Mouse{X: 4 + 30, Y: 1, Action: Drag}) // past the line end
	if c.Mode() != vim.Visual {
		t.Fatalf("drag: mode %v", c.Mode())
	}
	if s := c.primary(); s.Anchor != 9 || s.Head != 13 {
		t.Fatalf("drag: %+v", s)
	}
	c.Mouse(Mouse{Action: Release})
	keys(c, "d")
	if text(c) != "one two\n\t\n" {
		t.Fatalf("delete after drag: %q", text(c))
	}

	tick()
	c.Mouse(Mouse{X: 4 + 1, Y: 0, Action: Press})
	c.Mouse(Mouse{X: 4 + 1, Y: 0, Action: Release})
	c.Mouse(Mouse{X: 4 + 1, Y: 0, Action: Press})
	if s := c.primary(); s.Anchor != 0 || s.Head != 2 || c.Mode() != vim.Visual {
		t.Fatalf("double click: %+v %v", s, c.Mode())
	}
	c.Mouse(Mouse{X: 4 + 1, Y: 0, Action: Press})
	if s := c.primary(); s.Anchor != 0 || s.Head != 7 {
		t.Fatalf("triple click: %+v", s)
	}

	tick()
	keys(c, "<Esc>i")
	c.Mouse(Mouse{X: 4 + 3, Y: 0, Action: Press})
	if c.Mode() != vim.Insert || head(c) != 3 {
		t.Fatalf("click in insert mode: %v head %d", c.Mode(), head(c))
	}
}

func TestCopyEditorSelection(t *testing.T) {
	c, _ := newCore(t, "one two\nтри\n")
	c.Mouse(Mouse{X: 5, Y: 0, Action: Press})
	c.Mouse(Mouse{X: 6, Y: 1, Action: Drag})
	c.Mouse(Mouse{X: 6, Y: 1, Action: Release})
	c.Key("<C-c>")
	if got, ok := c.TakeClipboard(); !ok || got != "ne two\nтри" {
		t.Fatalf("clipboard = (%q, %v)", got, ok)
	}
	if c.Mode() != vim.Visual {
		t.Fatalf("copying left selection mode: %v", c.Mode())
	}
	if got := c.doc.ed.Register('+').Values; len(got) != 1 || got[0] != "ne two\nтри" {
		t.Fatalf("clipboard register = %q", got)
	}
}

func TestWheel(t *testing.T) {
	c, _ := newCore(t, strings.Repeat("x\n", 100))
	c.Mouse(Mouse{Action: WheelDown})
	c.Mouse(Mouse{Action: WheelDown})
	if c.top != 6 || head(c) != 0 {
		t.Fatalf("top %d head %d", c.top, head(c))
	}
	c.Mouse(Mouse{Action: WheelUp})
	if c.top != 3 {
		t.Fatalf("top %d", c.top)
	}
	keys(c, "j") // a key brings the cursor back into view
	if c.top != 0 {
		t.Fatalf("top %d after a key", c.top)
	}
}

func TestPaste(t *testing.T) {
	c, _ := newCore(t, "ab\n")
	keys(c, "l")
	c.Paste(true)
	keys(c, "dd:q<CR>") // must be inserted, not run
	c.Paste(false)
	if text(c) != "add:q\nb\n" || c.Quit() {
		t.Fatalf("paste: %q", text(c))
	}
	keys(c, "u")
	if text(c) != "ab\n" {
		t.Fatalf("paste is not one undo step: %q", text(c))
	}
}

func TestPasteLineEndings(t *testing.T) {
	for _, tc := range []struct {
		name string
		keys string
		want string
	}{
		{name: "lf", keys: "one<C-j>two<C-j>three", want: "one\ntwo\nthree\n"},
		{name: "cr", keys: "one<CR>two<CR>three", want: "one\ntwo\nthree\n"},
		{name: "crlf", keys: "one<CR><C-j>two<CR><C-j>three", want: "one\ntwo\nthree\n"},
		{name: "blank lines lf", keys: "one<C-j><C-j>two", want: "one\n\ntwo\n"},
		{name: "blank lines crlf", keys: "one<CR><C-j><CR><C-j>two", want: "one\n\ntwo\n"},
		{name: "tabs and lf", keys: "<Tab>a<C-j><C-i>b", want: "\ta\n\tb\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, _ := newCore(t, "\n")
			c.Paste(true)
			keys(c, tc.keys)
			c.Paste(false)
			if got := text(c); got != tc.want {
				t.Fatalf("normal paste = %q, want %q", got, tc.want)
			}

			c2, _ := newCore(t, "\n")
			keys(c2, "i")
			c2.Paste(true)
			keys(c2, tc.keys)
			c2.Paste(false)
			if got := text(c2); got != tc.want {
				t.Fatalf("insert paste = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestPasteTargets(t *testing.T) {
	t.Run("chat tile keeps newlines without submitting", func(t *testing.T) {
		c, _ := newCore(t, "buf\n")
		c.ShowChat("agent-1", "acp", nil, false, "")
		c.Paste(true)
		for _, k := range vim.Keys("line1<C-j>line2<CR><C-j>line3") {
			if !c.TerminalKey(k) {
				t.Fatalf("TerminalKey(%q) = false while pasting", k)
			}
		}
		c.Paste(false)
		if c.chat.input != "line1\nline2\nline3" {
			t.Fatalf("chat input = %q, want %q", c.chat.input, "line1\nline2\nline3")
		}
		if c.chatReq != nil {
			t.Fatalf("paste submitted chat prompt: %+v", c.chatReq)
		}
		if got := text(c); got != "buf\n" {
			t.Fatalf("editor buffer modified by chat paste: %q", got)
		}
	})

	t.Run("commit tile keeps newlines", func(t *testing.T) {
		c, _ := newCore(t, "buf\n")
		c.git.root = t.TempDir()
		c.openCommit("")
		c.git.commit.focus = 1
		c.Paste(true)
		for _, k := range vim.Keys("subject<C-j><C-j>body") {
			c.TerminalKey(k)
		}
		c.Paste(false)
		if got := string(c.git.commit.message); got != "subject\n\nbody" {
			t.Fatalf("commit message = %q, want %q", got, "subject\n\nbody")
		}
		if got := text(c); got != "buf\n" {
			t.Fatalf("editor buffer modified by commit paste: %q", got)
		}
	})

	t.Run("git branch form accepts paste and trims outer newlines", func(t *testing.T) {
		c, _ := newCore(t, "buf\n")
		c.git.root = t.TempDir()
		c.openGitBranchForm("main")
		c.Paste(true)
		for _, k := range vim.Keys("feat/my-branch<C-j>") {
			if !c.TerminalKey(k) {
				t.Fatalf("TerminalKey(%q) = false while pasting", k)
			}
		}
		c.Paste(false)
		if got := string(c.git.branchForm.name); got != "feat/my-branch" {
			t.Fatalf("branch form name = %q, want %q", got, "feat/my-branch")
		}
		if got := text(c); got != "buf\n" {
			t.Fatalf("editor buffer modified by branch paste: %q", got)
		}
	})

	t.Run("git tile ignores paste when branch form is closed", func(t *testing.T) {
		c, _ := newCore(t, "buf\n")
		c.git.root = t.TempDir()
		c.openGitBranchesTile()
		c.Paste(true)
		for _, k := range vim.Keys("ignored") {
			c.TerminalKey(k)
		}
		c.Paste(false)
		if got := text(c); got != "buf\n" {
			t.Fatalf("editor buffer modified by git tile paste: %q", got)
		}
	})

	t.Run("commit tile click message focuses input for paste", func(t *testing.T) {
		c, _ := newCore(t, "buf\n")
		c.Resize(80, 24)
		c.git.root = t.TempDir()
		c.openCommit("")
		idx := c.terminalIndex(commitPanelID)
		if idx < 0 {
			t.Fatal("commit tile not open")
		}
		x, y, _, h := c.terminalRect(idx)
		c.Mouse(Mouse{X: x + 2, Y: y + h - 3, Action: Press})
		if c.git.commit.focus != 1 {
			t.Fatalf("commit focus after clicking message = %d, want 1", c.git.commit.focus)
		}
		c.Paste(true)
		for _, k := range vim.Keys("fix: paste<C-j>details") {
			c.TerminalKey(k)
		}
		c.Paste(false)
		if got := string(c.git.commit.message); got != "fix: paste\ndetails" {
			t.Fatalf("commit message = %q, want %q", got, "fix: paste\ndetails")
		}
	})

	t.Run("palette over PTY tile routes paste to core", func(t *testing.T) {
		c, _ := newCore(t, "buf\n")
		c.ShowTerminal("agent-1", "sh", term.Frame{Width: 40, Height: 10})
		if _, pty := c.ActivePTY(); !pty {
			t.Fatal("expected ActivePTY() = true when PTY has focus")
		}
		c.openGitBasePicker(0, 0)
		if _, pty := c.ActivePTY(); pty {
			t.Fatal("expected ActivePTY() = false while palette is open")
		}
		c.Paste(true)
		for _, k := range vim.Keys("origin/main<C-j>") {
			c.TerminalKey(k)
		}
		c.Paste(false)
		if got := string(c.palette.query); got != "origin/main" {
			t.Fatalf("palette query = %q, want %q", got, "origin/main")
		}
	})

	t.Run("command line flattens newlines", func(t *testing.T) {
		c, _ := newCore(t, "buf\n")
		keys(c, ":")
		c.Paste(true)
		keys(c, "e<C-j>foo")
		c.Paste(false)
		if got := string(c.cmd); got != "e foo" {
			t.Fatalf("cmd = %q, want %q", got, "e foo")
		}
	})
}

func TestCommands(t *testing.T) {
	c, _ := newCore(t, "a\nb\nc\n")
	keys(c, ":3<CR>")
	if head(c) != 4 {
		t.Fatalf(":3 head %d", head(c))
	}
	keys(c, ":keys select<CR>")
	if c.km.Name() != "select" {
		t.Fatal("keys not switched")
	}
	keys(c, ":nope<CR>")
	if msg, isErr := c.Message(); !isErr || !strings.Contains(msg, "nope") {
		t.Fatalf("message %q", msg)
	}
	keys(c, ":abc<BS><BS><BS><BS>")
	if c.inCmd {
		t.Fatal("backspace on an empty command line should close it")
	}
	keys(c, "f:") // ":" as an argument is not the command line
	if c.inCmd {
		t.Fatal(": after f opened the command line")
	}
}

func TestDiff(t *testing.T) {
	for _, tc := range []struct{ a, b, want string }{
		{"hello world", "hello brave world", "6-6 \"brave \""},
		{"ёж", "ёя", "2-4 \"я\""}, // the edit starts at a rune boundary
		{"abc", "", "0-3 \"\""},
		{"", "x", "0-0 \"x\""},
		{"aaa", "aa", "2-3 \"\""},
	} {
		e, ok := diff([]byte(tc.a), []byte(tc.b))
		if !ok {
			t.Fatalf("%q -> %q: no edit", tc.a, tc.b)
		}
		got := fmt.Sprintf("%d-%d %q", e.Start, e.End, e.Text)
		if got != tc.want {
			t.Errorf("%q -> %q: %s, want %s", tc.a, tc.b, got, tc.want)
		}
		if res := tc.a[:e.Start] + string(e.Text) + tc.a[e.End:]; res != tc.b {
			t.Errorf("%q -> %q: applying gives %q", tc.a, tc.b, res)
		}
	}
	if _, ok := diff([]byte("x"), []byte("x")); ok {
		t.Error("edit for equal texts")
	}
}

func TestProjectTitleAndStatus(t *testing.T) {
	root := filepath.Join(t.TempDir(), "myproj")
	sub := filepath.Join(root, "pkg")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.com/myproj\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(sub, "main.go")
	if err := os.WriteFile(file, []byte("package pkg\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg := config.Default().Editor
	cfg.ToolStrip = false
	c, err := New(cfg, file)
	if err != nil {
		t.Fatal(err)
	}
	c.Resize(80, 10)

	if got := c.Title(); got != "myproj — main.go" {
		t.Fatalf("Title() = %q, want %q", got, "myproj — main.go")
	}
	keys(c, "ix<Esc>")
	if got := c.Title(); got != "myproj — main.go [+]" {
		t.Fatalf("dirty Title() = %q, want %q", got, "myproj — main.go [+]")
	}
	keys(c, "u:w<CR>")

	lines, _ := rows(c)
	if !strings.Contains(lines[8], "myproj") {
		t.Fatalf("status bar missing project name: %q", lines[8])
	}
	if c.projectStatusEnd <= c.projectStatusStart {
		t.Fatalf("projectStatus hit range not recorded: %d..%d", c.projectStatusStart, c.projectStatusEnd)
	}

	// Clicking the project name in the status bar opens the Project tile.
	c.Mouse(Mouse{X: c.projectStatusStart, Y: 8, Action: Press})
	if !c.projectOpen() || !c.projectFocused() {
		t.Fatalf("clicking project badge did not open/focus Project tile")
	}
	if got := c.Title(); got != "myproj — Project" {
		t.Fatalf("Project tile Title() = %q, want %q", got, "myproj — Project")
	}
	c.FocusEditor()

	// PTY agent and ACP chat keep the project prefix.
	c.ShowTerminal("a1", "kimi", term.Frame{Width: 20, Height: 4})
	if got := c.Title(); got != "myproj — agent: kimi" {
		t.Fatalf("PTY Title() = %q, want %q", got, "myproj — agent: kimi")
	}
	c.HideTerminal()

	c.ShowChat("c1", "agy", nil, false, "idle")
	if got := c.Title(); got != "myproj — chat: agy" {
		t.Fatalf("chat Title() = %q, want %q", got, "myproj — chat: agy")
	}
	c.FocusEditor()

	// Explicit session name overrides the folder name.
	c.SetProject(sub, "backend")
	if got := c.Title(); got != "backend — main.go" {
		t.Fatalf("custom name Title() = %q, want %q", got, "backend — main.go")
	}

	// Scratch buffer inherits project directory from SetProject.
	scratch, err := New(cfg, "")
	if err != nil {
		t.Fatal(err)
	}
	scratch.SetProject(root, "")
	if got := scratch.Title(); got != "myproj — [scratch]" {
		t.Fatalf("scratch Title() = %q, want %q", got, "myproj — [scratch]")
	}

	// Empty project name falls back to ezh.
	scratch.project.name = ""
	if got := scratch.Title(); got != "ezh — [scratch]" {
		t.Fatalf("fallback Title() = %q, want %q", got, "ezh — [scratch]")
	}
}
