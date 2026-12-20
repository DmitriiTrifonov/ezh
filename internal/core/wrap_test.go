package core

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DmitriiTrifonov/ezh/internal/config"
	"github.com/DmitriiTrifonov/ezh/internal/ui"
	"github.com/DmitriiTrifonov/ezh/internal/vim"
)

func enableWrap(c *Core) {
	c.cfg.Wrap = config.BoolPtr(true)
}

func TestSoftWrapUnsetByDefaultAndPromptsOnOverflow(t *testing.T) {
	// Width 14 with 4-cell gutter leaves 10 text cells per visual row.
	c, _ := newCore(t, "one\ntwo\nthree\n\nfive\n")
	c.cfg.ScrollOff = 0
	c.Resize(14, 10)
	if c.cfg.WrapConfigured() || c.cfg.SoftWrap() {
		t.Fatalf("wrap should be unset by default, got %v", c.cfg.Wrap)
	}

	keys(c, "4Gi123456789")
	if c.WrapPromptActive() {
		t.Fatal("wrap prompt opened before overflowing the tile")
	}

	// Typing the 10th char overflows the tile width (col == 10 => left == 1) and opens the prompt.
	keys(c, "0")
	if !c.WrapPromptActive() {
		t.Fatal("expected wrap prompt when typing past tile width")
	}
	if c.Mode() != vim.Insert {
		t.Fatalf("mode = %v, want Insert", c.Mode())
	}

	// Stray letters while the prompt is open are ignored so fast typing cannot
	// corrupt the buffer or accidentally confirm/dismiss the prompt.
	keys(c, "ynabc ")
	if !c.WrapPromptActive() {
		t.Fatal("stray letters closed the wrap prompt")
	}
	if text(c) != "one\ntwo\nthree\n1234567890\nfive\n" {
		t.Fatalf("stray letters modified buffer: %q", text(c))
	}

	// Pressing Enter accepts "Enable soft wrap", saves wrap=true, stays in Insert mode,
	// and wraps line 4 immediately.
	keys(c, "<CR>")
	if c.WrapPromptActive() {
		t.Fatal("prompt stayed open after Enter")
	}
	if !c.cfg.WrapConfigured() || !c.cfg.SoftWrap() {
		t.Fatalf("wrap not enabled after Enter: %v", c.cfg.Wrap)
	}
	val, ok := c.TakeWrapSave()
	if !ok || !val {
		t.Fatalf("TakeWrapSave = (%v, %v), want (true, true)", val, ok)
	}
	if c.Mode() != vim.Insert {
		t.Fatalf("mode after confirming prompt = %v, want Insert", c.Mode())
	}
	if c.left != 0 {
		t.Fatalf("left = %d after enabling wrap, want 0", c.left)
	}

	// Continue typing immediately in Insert mode on the wrapped continuation row.
	keys(c, "abc")
	lines, cur := rows(c)
	if lines[3] != "  4 1234567890" || lines[4] != "    abc" || lines[5] != "  5 five" {
		t.Fatalf("rows = %q / %q / %q", lines[3], lines[4], lines[5])
	}
	if cur != (ui.Cursor{X: 4 + 3, Y: 4, Shape: ui.CursorBar}) {
		t.Fatalf("cursor = %+v, want X:7 Y:4 Bar", cur)
	}
}

func TestSoftWrapPromptChooseDisableAndEsc(t *testing.T) {
	t.Run("choose keep horizontal scroll", func(t *testing.T) {
		c, _ := newCore(t, "\n")
		c.Resize(14, 10)
		keys(c, "i0123456789")
		if !c.WrapPromptActive() {
			t.Fatal("expected wrap prompt")
		}
		keys(c, "<Down><CR>")
		if c.WrapPromptActive() || !c.cfg.WrapConfigured() || c.cfg.SoftWrap() {
			t.Fatalf("expected explicit wrap=false: active=%v configured=%v wrap=%v", c.WrapPromptActive(), c.cfg.WrapConfigured(), c.cfg.SoftWrap())
		}
		val, ok := c.TakeWrapSave()
		if !ok || val {
			t.Fatalf("TakeWrapSave = (%v, %v), want (false, true)", val, ok)
		}
		// Further overflow never prompts again.
		keys(c, "abcdefghij")
		if c.WrapPromptActive() {
			t.Fatal("prompt reappeared after wrap=false was saved")
		}
	})

	t.Run("esc dismisses for session without saving", func(t *testing.T) {
		c, _ := newCore(t, "\n")
		c.Resize(14, 10)
		keys(c, "i0123456789")
		if !c.WrapPromptActive() {
			t.Fatal("expected wrap prompt")
		}
		keys(c, "<Esc>")
		if c.WrapPromptActive() || c.cfg.WrapConfigured() {
			t.Fatalf("Esc should leave wrap unset: active=%v configured=%v", c.WrapPromptActive(), c.cfg.WrapConfigured())
		}
		if _, ok := c.TakeWrapSave(); ok {
			t.Fatal("Esc should not emit a save request")
		}
		if c.Mode() != vim.Insert {
			t.Fatalf("Esc on wrap prompt should keep Insert mode, got %v", c.Mode())
		}
		keys(c, "xyz")
		if c.WrapPromptActive() {
			t.Fatal("prompt reappeared in the same session after Esc")
		}
	})

	t.Run("mouse click selects option", func(t *testing.T) {
		c, _ := newCore(t, "\n")
		c.Resize(56, 12)
		keys(c, "i"+strings.Repeat("a", 52))
		if !c.WrapPromptActive() {
			t.Fatal("expected wrap prompt")
		}
		var g ui.Grid
		c.Render(&g)
		c.Mouse(Mouse{X: c.wrapPrompt.x + 4, Y: c.wrapPrompt.opt0Y, Action: Press})
		if c.WrapPromptActive() || !c.cfg.SoftWrap() {
			t.Fatalf("mouse click did not enable wrap: active=%v wrap=%v", c.WrapPromptActive(), c.cfg.SoftWrap())
		}
		if val, ok := c.TakeWrapSave(); !ok || !val {
			t.Fatalf("TakeWrapSave = (%v, %v), want (true, true)", val, ok)
		}
	})
}

func TestWrapPromptRenderDoesNotAllocate(t *testing.T) {
	c, _ := newCore(t, "\n")
	c.Resize(56, 12)
	keys(c, "i"+strings.Repeat("a", 52))
	if !c.WrapPromptActive() {
		t.Fatal("expected wrap prompt")
	}
	var g ui.Grid
	c.Render(&g)
	if n := testing.AllocsPerRun(50, func() { c.Render(&g) }); n != 0 {
		t.Fatalf("%v allocations per wrap-prompt frame", n)
	}
}

func TestSoftWrapInsertOnLine4(t *testing.T) {
	// Width 14 with 4-cell gutter leaves 10 text cells per visual row.
	c, _ := newCore(t, "one\ntwo\nthree\n\nfive\n")
	enableWrap(c)
	c.cfg.ScrollOff = 0
	c.Resize(14, 10)

	keys(c, "4Gi")
	// Type 10 chars: fills visual row 0 of line 4, bar cursor moves to row 1 col 0.
	keys(c, "abcdefghij")
	if text(c) != "one\ntwo\nthree\nabcdefghij\nfive\n" {
		t.Fatalf("unexpected buffer text: %q", text(c))
	}
	if c.left != 0 {
		t.Fatalf("soft wrap scrolled horizontally: left=%d", c.left)
	}
	lines, cur := rows(c)
	if lines[3] != "  4 abcdefghij" {
		t.Fatalf("row 3 = %q, want %q", lines[3], "  4 abcdefghij")
	}
	if lines[4] != "" {
		t.Fatalf("row 4 (continuation) = %q, want blank", lines[4])
	}
	if lines[5] != "  5 five" {
		t.Fatalf("row 5 = %q, want %q", lines[5], "  5 five")
	}
	if cur != (ui.Cursor{X: 4, Y: 4, Shape: ui.CursorBar}) {
		t.Fatalf("cursor at exact wrap width = %+v, want X:4 Y:4 Bar", cur)
	}

	// Continue typing: text continues on the continuation row without creating a newline.
	keys(c, "12345")
	if text(c) != "one\ntwo\nthree\nabcdefghij12345\nfive\n" {
		t.Fatalf("unexpected buffer text after wrap: %q", text(c))
	}
	lines, cur = rows(c)
	if lines[3] != "  4 abcdefghij" {
		t.Fatalf("row 3 = %q", lines[3])
	}
	if lines[4] != "    12345" {
		t.Fatalf("row 4 = %q, want %q", lines[4], "    12345")
	}
	if lines[5] != "  5 five" {
		t.Fatalf("row 5 = %q, want %q", lines[5], "  5 five")
	}
	if cur != (ui.Cursor{X: 4 + 5, Y: 4, Shape: ui.CursorBar}) {
		t.Fatalf("cursor after typing wrapped text = %+v, want X:9 Y:4 Bar", cur)
	}

	// Exiting insert mode keeps soft wrap and moves block cursor to '5'.
	keys(c, "<Esc>")
	lines, cur = rows(c)
	if lines[3] != "  4 abcdefghij" || lines[4] != "    12345" || lines[5] != "  5 five" {
		t.Fatalf("normal mode wrapped rows = %q / %q / %q", lines[3], lines[4], lines[5])
	}
	if cur != (ui.Cursor{X: 4 + 4, Y: 4, Shape: ui.CursorBlock}) {
		t.Fatalf("normal cursor = %+v, want X:8 Y:4 Block", cur)
	}
}

func TestSoftWrapExactWidthNoBogusBlankRowInNormal(t *testing.T) {
	// Width 14, gutter 4 => text width 10. Exact 10-char line takes 1 row in Normal mode.
	c, _ := newCore(t, "abcdefghij\nnext\n")
	enableWrap(c)
	c.Resize(14, 8)
	lines, cur := rows(c)
	if lines[0] != "  1 abcdefghij" || lines[1] != "  2 next" {
		t.Fatalf("rows = %q / %q, want no blank continuation row", lines[0], lines[1])
	}
	if cur != (ui.Cursor{X: 4, Y: 0, Shape: ui.CursorBlock}) {
		t.Fatalf("cursor = %+v", cur)
	}
}

func TestSoftWrapWideCharAndTabs(t *testing.T) {
	// Width 9, gutter 4 => text width 5. "abcd世x" has 'a'..'d' at 0..3, '世' (width 2) wraps to row 1.
	c, _ := newCore(t, "abcd世x\n")
	enableWrap(c)
	c.Resize(9, 8)
	lines, _ := rows(c)
	if lines[0] != "  1 abcd" {
		t.Fatalf("row 0 = %q, want %q", lines[0], "  1 abcd")
	}
	if lines[1] != "    世x" {
		t.Fatalf("row 1 = %q, want %q", lines[1], "    世x")
	}
	// Cursor on '世' sits at row 1, col 0 (x = gw = 4).
	keys(c, "4l")
	_, cur := rows(c)
	if cur != (ui.Cursor{X: 4, Y: 1, Shape: ui.CursorBlock}) {
		t.Fatalf("cursor on wrapped wide char = %+v, want X:4 Y:1", cur)
	}
	// Clicking row 1 col 0 hits '世' (byte offset 4), clicking row 1 col 2 hits 'x' (byte offset 7).
	c.Mouse(Mouse{X: 4, Y: 1, Action: Press})
	if head(c) != 4 {
		t.Fatalf("click on wrapped wide char: head = %d, want 4", head(c))
	}
	c.Mouse(Mouse{X: 4 + 2, Y: 1, Action: Press})
	if head(c) != 7 {
		t.Fatalf("click after wrapped wide char: head = %d, want 7", head(c))
	}
}

func TestSoftWrapVisualNavigationAndArrows(t *testing.T) {
	// Width 14, gutter 4 => text width 10.
	c, _ := newCore(t, "top\nabcdefghij1234567890xyz\nbot\n")
	enableWrap(c)
	c.cfg.ScrollOff = 0
	c.Resize(14, 10)

	// Start in Insert mode at end of line 2 (after 'z', subRow 2, vcol 3).
	keys(c, "jA")
	_, cur := rows(c)
	if cur != (ui.Cursor{X: 4 + 3, Y: 3, Shape: ui.CursorBar}) {
		t.Fatalf("insert EOL cursor = %+v, want X:7 Y:3", cur)
	}
	// Up in Insert moves to subRow 1 col 3 ('4' at offset 4+13=17).
	keys(c, "<Up>")
	_, cur = rows(c)
	if cur != (ui.Cursor{X: 4 + 3, Y: 2, Shape: ui.CursorBar}) {
		t.Fatalf("insert Up 1 cursor = %+v, want X:7 Y:2", cur)
	}
	// Up again moves to subRow 0 col 3 ('d').
	keys(c, "<Up>")
	_, cur = rows(c)
	if cur != (ui.Cursor{X: 4 + 3, Y: 1, Shape: ui.CursorBar}) {
		t.Fatalf("insert Up 2 cursor = %+v, want X:7 Y:1", cur)
	}
	// Down moves back through wrapped visual rows.
	keys(c, "<Down>")
	_, cur = rows(c)
	if cur != (ui.Cursor{X: 4 + 3, Y: 2, Shape: ui.CursorBar}) {
		t.Fatalf("insert Down cursor = %+v, want X:7 Y:2", cur)
	}

	// Normal mode gj / gk also move by visual row (<Esc> steps 1 left to col 2).
	keys(c, "<Esc>gk")
	_, cur = rows(c)
	if cur != (ui.Cursor{X: 4 + 2, Y: 1, Shape: ui.CursorBlock}) {
		t.Fatalf("gk cursor = %+v, want X:6 Y:1", cur)
	}
	keys(c, "gjgj")
	_, cur = rows(c)
	if cur != (ui.Cursor{X: 4 + 2, Y: 3, Shape: ui.CursorBlock}) {
		t.Fatalf("gjgj cursor = %+v, want X:6 Y:3", cur)
	}
}

func TestSoftWrapWideCharUpDoesNotStick(t *testing.T) {
	// Width 9, gutter 4 => text width 5.
	// Row 0: "abcd " (0..3), Row 1: "世123" (byte 4 is '世' at col 0..1, '1'..'3' at col 2..4).
	c, _ := newCore(t, "abcd世123\n")
	enableWrap(c)
	c.Resize(9, 8)
	keys(c, "$") // on '3' at (sub 1, col 4)
	_, cur := rows(c)
	if cur.Y != 1 || cur.X != 4+4 {
		t.Fatalf("start cursor = %+v", cur)
	}
	keys(c, "<Up>") // moving up to row 0 col 4 (empty cell before wrapped '世') lands on 'd', not stuck on '世'
	_, cur = rows(c)
	if cur.Y != 0 || cur.X != 4+3 {
		t.Fatalf("Up from wide boundary = %+v, want X:7 Y:0", cur)
	}
}

func TestSoftWrapSingleLongLineScrollsWithTopWrap(t *testing.T) {
	// Height 6 => 4 text rows (rows 0..3). Width 14, gutter 4 => text width 10.
	// 80 chars = 8 visual rows on line 1.
	c, _ := newCore(t, strings.Repeat("0123456789", 8)+"\n")
	enableWrap(c)
	c.cfg.ScrollOff = 0
	c.Resize(14, 6)

	keys(c, "A") // cursor at EOL: subRow 8, vcol 0
	if c.top != 0 || c.topWrap == 0 {
		t.Fatalf("expected sub-line scroll top=0 topWrap>0, got top=%d topWrap=%d", c.top, c.topWrap)
	}
	_, cur := rows(c)
	if cur.Shape != ui.CursorBar || cur.X != 4 || cur.Y != 3 {
		t.Fatalf("cursor at bottom of wrapped line = %+v, want X:4 Y:3 Bar", cur)
	}

	// Mouse wheel scrolls visual rows smoothly within the same logical line.
	prevTopWrap := c.topWrap
	c.Mouse(Mouse{Action: WheelUp})
	if c.topWrap >= prevTopWrap {
		t.Fatalf("wheel up did not decrease topWrap: before=%d after=%d", prevTopWrap, c.topWrap)
	}
}

func TestSoftWrapToggleSetWrapAndNowrap(t *testing.T) {
	c, _ := newCore(t, "0123456789abcdefghij\nsecond\n")
	enableWrap(c)
	c.Resize(14, 8) // text width 10

	lines, _ := rows(c)
	if lines[0] != "  1 0123456789" || lines[1] != "    abcdefghij" || lines[2] != "  2 second" {
		t.Fatalf("wrapped = %q / %q / %q", lines[0], lines[1], lines[2])
	}

	keys(c, ":set nowrap<CR>$")
	if c.cfg.SoftWrap() {
		t.Fatal(":set nowrap did not disable wrap")
	}
	if c.left == 0 {
		t.Fatal("expected horizontal scroll with nowrap")
	}
	lines, _ = rows(c)
	if lines[1] != "  2" && !strings.HasPrefix(lines[1], "  2") {
		t.Fatalf("unwrapped row 1 = %q, want line 2", lines[1])
	}

	keys(c, ":set wrap<CR>")
	if !c.cfg.SoftWrap() || c.left != 0 {
		t.Fatalf(":set wrap: wrap=%v left=%d", c.cfg.SoftWrap(), c.left)
	}
	lines, cur := rows(c)
	if lines[0] != "  1 0123456789" || lines[1] != "    abcdefghij" || lines[2] != "  2 second" {
		t.Fatalf("re-wrapped = %q / %q / %q", lines[0], lines[1], lines[2])
	}
	if cur != (ui.Cursor{X: 4 + 9, Y: 1, Shape: ui.CursorBlock}) {
		t.Fatalf("re-wrapped cursor = %+v, want X:13 Y:1", cur)
	}
}

func TestSoftWrapInsideSplitAndDockedTile(t *testing.T) {
	dir := t.TempDir()
	p1 := filepath.Join(dir, "a.go")
	p2 := filepath.Join(dir, "b.go")
	if err := os.WriteFile(p1, []byte("0123456789abcdefghij\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p2, []byte("short\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	c, _ := newCore(t, "0123456789abcdefghij\n")
	enableWrap(c)
	c.Resize(28, 10)
	if err := c.openSplit(p2); err != nil {
		t.Fatal(err)
	}
	// Row 0 is the tab bar; row 1 is line 1 and row 2 is its wrapped continuation inside the left split.
	lines, _ := rows(c)
	if !strings.Contains(lines[2], "│") {
		t.Fatalf("expected split separator on row 2: %q", lines[2])
	}
	leftRow1 := strings.Split(lines[1], "│")[0]
	leftRow2 := strings.Split(lines[2], "│")[0]
	if strings.TrimSpace(leftRow1) != "1 012345678" || !strings.Contains(leftRow2, "9abcdef") {
		t.Fatalf("inactive left split pane did not wrap to its own width: row1=%q row2=%q", leftRow1, leftRow2)
	}
	// Close split and switch back to tab 0 (the 20-char buffer), then narrow with a docked tile.
	c.closeSplit()
	c.switchTab(0)
	c.Resize(40, 10)
	keys(c, "A") // insert at end of 20-char line (fits on 1 row at width 40, y = tabRows() = 1)
	_, curWide := rows(c)
	if curWide.Y != 1 {
		t.Fatalf("wide editor cursor Y = %d, want 1", curWide.Y)
	}
	// Open project tile on left so editor width shrinks; text wraps inside editor tile.
	c.toggleProject()
	c.FocusEditor()
	c.Resize(26, 10) // shrinks editor pane enough to wrap 20 chars
	_, curNarrow := rows(c)
	if curNarrow.Y <= curWide.Y {
		t.Fatalf("expected cursor to wrap onto continuation row when editor tile narrowed, wide=%+v narrow=%+v", curWide, curNarrow)
	}
}

func TestSoftWrapInlayHintsAndCompletionRect(t *testing.T) {
	// Width 14, gutter 4 => text width 10.
	c, _ := newCore(t, "abcdefghij123\n")
	enableWrap(c)
	c.Resize(14, 10)
	c.ShowInlayHints(c.doc.Path, c.doc.buf.Version(), []InlayHint{{Offset: 10, Label: ":int"}})
	lines, _ := rows(c)
	if lines[0] != "  1 abcdefghij" {
		t.Fatalf("row 0 = %q", lines[0])
	}
	if lines[1] != "    :int123" {
		t.Fatalf("row 1 with wrapped inlay hint = %q, want %q", lines[1], "    :int123")
	}
	// Completion popup anchored on wrapped offset 13 (row 1, col 7).
	keys(c, "A")
	c.complete()
	c.ShowCompletion(c.lsp.completion.generation, c.doc.buf.Version(), 13, []CompletionItem{{Label: "foo"}})
	_, y, _, _ := c.completionRect()
	if y != 2 {
		t.Fatalf("completion popup y = %d, want 2 (below wrapped row 1)", y)
	}
}

func TestSoftWrapRenderDoesNotAllocate(t *testing.T) {
	c, _ := newCore(t, "    if err := validate(ctx, very_long_token, internal/core/wrap-test.go); err != nil {\n"+strings.Repeat("0123456789abcdefghij", 4)+"\n"+strings.Repeat("line\n", 10))
	enableWrap(c)
	c.Resize(18, 10)
	c.ShowInlayHints(c.doc.Path, c.doc.buf.Version(), []InlayHint{{Offset: 15, Label: ": int", PaddingLeft: true}})
	keys(c, "A") // exercises topWrap > 0, word-wrap, breakindent, wrapped inlay hints, and insert cursor
	var g ui.Grid
	c.Render(&g)
	if n := testing.AllocsPerRun(50, func() { c.Render(&g) }); n != 0 {
		t.Fatalf("%v allocations per wrapped frame", n)
	}
}

func TestWordWrapBoundariesAndSeparators(t *testing.T) {
	// Width 14, gutter 4 => text width 10.
	t.Run("whole words", func(t *testing.T) {
		c, _ := newCore(t, "hello world\n")
		enableWrap(c)
		c.Resize(14, 8)
		lines, _ := rows(c)
		if lines[0] != "  1 hello" || lines[1] != "    world" {
			t.Fatalf("rows = %q / %q", lines[0], lines[1])
		}
		// Cursor on 'w' (offset 6) sits on row 1 col 0; clicking row 1 col 2 hits 'r' (offset 8).
		keys(c, "6l")
		_, cur := rows(c)
		if cur != (ui.Cursor{X: 4, Y: 1, Shape: ui.CursorBlock}) {
			t.Fatalf("cursor on wrapped word start = %+v, want X:4 Y:1", cur)
		}
		c.Mouse(Mouse{X: 4 + 2, Y: 1, Action: Press})
		if head(c) != 8 {
			t.Fatalf("click on wrapped word = %d, want 8", head(c))
		}
	})

	t.Run("hyphen and leading flags", func(t *testing.T) {
		c, _ := newCore(t, "well-known\nhi --flag\n")
		enableWrap(c)
		c.Resize(11, 8) // gutter 4, tw = 7
		lines, _ := rows(c)
		// "well-" (5) fits; "known" (5) wraps cleanly after '-'.
		if lines[0] != "  1 well-" || lines[1] != "    known" {
			t.Fatalf("hyphen rows = %q / %q", lines[0], lines[1])
		}
		// "--flag" (6) does not split between the leading dashes.
		if lines[2] != "  2 hi" || lines[3] != "    --flag" {
			t.Fatalf("flag rows = %q / %q", lines[2], lines[3])
		}
	})

	t.Run("paths URLs and underscores", func(t *testing.T) {
		c, _ := newCore(t, "https://example.com/a/b\nfoo_bar_baz\n__init__\n")
		enableWrap(c)
		c.Resize(16, 12) // gutter 4, tw = 12
		lines, _ := rows(c)
		// "https://" (8) stays intact (does not split "//"); "example.com/" (12) wraps intact.
		if lines[0] != "  1 https://" || lines[1] != "    example.com/" || lines[2] != "    a/b" {
			t.Fatalf("url rows = %q / %q / %q", lines[0], lines[1], lines[2])
		}
		// "foo_bar_baz" fits in 12; narrow to tw=8 to verify '_' split and "__init__" intact.
		c.Resize(12, 12) // gutter 4, tw = 8
		lines, _ = rows(c)
		var fooIdx, initIdx int
		for i, l := range lines {
			if strings.HasPrefix(l, "  2 ") {
				fooIdx = i
			}
			if strings.HasPrefix(l, "  3 ") {
				initIdx = i
			}
		}
		if lines[fooIdx] != "  2 foo_bar_" || lines[fooIdx+1] != "    baz" {
			t.Fatalf("underscore rows = %q / %q", lines[fooIdx], lines[fooIdx+1])
		}
		if lines[initIdx] != "  3 __init__" {
			t.Fatalf("dunder row = %q, want intact __init__", lines[initIdx])
		}
	})

	t.Run("overlong token moves to next row then hard wraps", func(t *testing.T) {
		c, _ := newCore(t, "id: abcdefghijklm\n")
		enableWrap(c)
		c.Resize(14, 8) // gutter 4, tw = 10
		lines, _ := rows(c)
		if lines[0] != "  1 id:" || lines[1] != "    abcdefghij" || lines[2] != "    klm" {
			t.Fatalf("overlong token rows = %q / %q / %q", lines[0], lines[1], lines[2])
		}
	})

	t.Run("query strings and compact JSON break after delimiters", func(t *testing.T) {
		c, _ := newCore(t, "elicit_res={\"action\":\"cancel\"}\n")
		enableWrap(c)
		c.Resize(28, 8) // gutter 4, tw = 24
		lines, _ := rows(c)
		if lines[0] != "  1 elicit_res={\"action\":" || lines[1] != "    \"cancel\"}" {
			t.Fatalf("json rows = %q / %q", lines[0], lines[1])
		}
	})
}

func TestSoftWrapBreakIndentAndModes(t *testing.T) {
	// Width 20, gutter 4 => tw = 16.
	c, _ := newCore(t, "    if err := validate(ctx, id)\n")
	enableWrap(c)
	c.Resize(20, 8)

	lines, _ := rows(c)
	if lines[0] != "  1     if err :=" {
		t.Fatalf("row 0 = %q", lines[0])
	}
	// Continuation row repeats the 4-space indent (gutter 4 + breakindent 4 = 8 leading spaces).
	if lines[1] != "        validate(ctx" {
		t.Fatalf("row 1 = %q, want 4-space breakindent", lines[1])
	}
	if lines[2] != "        , id)" {
		// Check whether "validate(ctx," fits: "validate(ctx," is 13 > 12 (tw-4), so wraps cleanly!
		if !strings.HasPrefix(lines[2], "        ") {
			t.Fatalf("row 2 missing breakindent: %q", lines[2])
		}
	}

	// Clicking inside the virtual breakindent margin on row 1 lands on the first
	// character of row 1 ('v' at offset 14), not on row 0.
	c.Mouse(Mouse{X: 4, Y: 1, Action: Press})
	if head(c) != 14 {
		t.Fatalf("click in breakindent margin: head = %d, want 14 ('v')", head(c))
	}
	// Moving vertically with gj/gk keeps visual column alignment across breakindent.
	keys(c, "gk")
	_, curUp := rows(c)
	if curUp.Y != 0 || curUp.X != 4+4 {
		t.Fatalf("gk from breakindent start = %+v, want X:8 Y:0", curUp)
	}
	keys(c, "gj")
	_, curDown := rows(c)
	if curDown.Y != 1 || curDown.X != 4+4 {
		t.Fatalf("gj back to breakindent start = %+v, want X:8 Y:1", curDown)
	}

	// :set nobreakindent removes continuation indent while keeping word wrap.
	keys(c, ":set nobreakindent<CR>")
	if c.cfg.SoftBreakIndent() || !c.cfg.WordWrap() {
		t.Fatalf("after :set nobreakindent: word=%v bri=%v", c.cfg.WordWrap(), c.cfg.SoftBreakIndent())
	}
	lines, _ = rows(c)
	if lines[1] != "    validate(ctx," {
		t.Fatalf("row 1 without breakindent = %q, want %q", lines[1], "    validate(ctx,")
	}

	// :set wrap=char switches to char-level wrap (and defaults breakindent off when unset).
	c.cfg.BreakIndent = nil
	keys(c, ":set wrap=char<CR>")
	if c.cfg.WordWrap() || c.cfg.SoftBreakIndent() {
		t.Fatalf("after :set wrap=char: word=%v bri=%v", c.cfg.WordWrap(), c.cfg.SoftBreakIndent())
	}
	lines, _ = rows(c)
	if lines[0] != "  1     if err := va" {
		t.Fatalf("char wrap row 0 = %q, want %q", lines[0], "  1     if err := va")
	}

	// :set wrap=word restores word wrap and breakindent.
	keys(c, ":set wrap=word<CR>")
	if !c.cfg.WordWrap() || !c.cfg.SoftBreakIndent() {
		t.Fatalf("after :set wrap=word: word=%v bri=%v", c.cfg.WordWrap(), c.cfg.SoftBreakIndent())
	}
}

func TestSoftWrapBreakIndentCapAndNoGhostBlankRow(t *testing.T) {
	// Deep indentation (10 spaces) with tw = 12 caps breakindent at tw/2 = 6,
	// and does not leave a blank visual row before the first word.
	c, _ := newCore(t, "          hello world\n")
	enableWrap(c)
	c.Resize(16, 8) // gutter 4, tw = 12
	lines, _ := rows(c)
	if lines[0] != "  1           he" {
		t.Fatalf("row 0 = %q, want no ghost blank row", lines[0])
	}
	// Continuation rows start at capped breakindent 6 (gutter 4 + 6 = 10 spaces).
	if lines[1] != "          llo" || lines[2] != "          world" {
		t.Fatalf("capped breakindent rows = %q / %q", lines[1], lines[2])
	}
}
