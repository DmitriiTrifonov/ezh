package core

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DmitriiTrifonov/ezh/internal/config"
	"github.com/DmitriiTrifonov/ezh/internal/ui"
)

func newMarkdownCore(t *testing.T) *Core {
	t.Helper()
	path := filepath.Join(t.TempDir(), "README.md")
	content := "# Title\n\nHello **bold** and `code`.\n\n- [x] done\n- item\n\n> quote\n\n---\n\n```go\nfmt.Println()\n```\n"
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
	c.Resize(60, 20)
	return c
}

func TestMarkdownPreviewKeyAndRendering(t *testing.T) {
	c := newMarkdownCore(t)
	keys(c, "<Space>m")
	if !c.markdownPreview {
		t.Fatal("Space m did not open Markdown preview")
	}
	got := gridText(renderCoreGrid(c))
	for _, want := range []string{"Title", "Hello bold and code.", "☑ done", "• item", "│ quote", "fmt.Println()", "Source"} {
		if !strings.Contains(got, want) {
			t.Errorf("preview does not contain %q:\n%s", want, got)
		}
	}
	for _, unwanted := range []string{"# Title", "**bold**", "`code`", "- item", "```go"} {
		if strings.Contains(got, unwanted) {
			t.Errorf("preview contains raw markup %q:\n%s", unwanted, got)
		}
	}
	keys(c, "q")
	if c.markdownPreview {
		t.Fatal("q did not return to Markdown source")
	}
	if got := gridText(renderCoreGrid(c)); !strings.Contains(got, "**bold**") {
		t.Fatalf("source markup is not visible after leaving preview:\n%s", got)
	}
}

func TestMarkdownPreviewStatusButton(t *testing.T) {
	c := newMarkdownCore(t)
	g := renderCoreGrid(c)
	if c.markdownStatusEnd <= c.markdownStatusStart {
		t.Fatal("Markdown preview button has no hit area")
	}
	c.Mouse(Mouse{X: c.markdownStatusStart, Y: g.H - 2, Action: Press})
	if !c.markdownPreview {
		t.Fatal("clicking Preview did not open preview")
	}
	c.Mouse(Mouse{X: c.markdownStatusStart, Y: g.H - 2, Action: Press})
	if c.markdownPreview {
		t.Fatal("clicking Source did not close preview")
	}
}

func TestMarkdownPreviewIsPerTab(t *testing.T) {
	c := newMarkdownCore(t)
	keys(c, "<Space>m")
	if err := c.openTab(""); err != nil {
		t.Fatal(err)
	}
	if c.markdownPreview {
		t.Fatal("new tab inherited preview")
	}
	c.switchTab(0)
	if !c.markdownPreview {
		t.Fatal("returning to Markdown tab lost preview state")
	}
}

func TestMarkdownPreviewRenderDoesNotAllocate(t *testing.T) {
	c := newMarkdownCore(t)
	c.Resize(20, 10) // force soft wrap across headings, lists, quotes and code
	keys(c, "<Space>m")
	keys(c, "j")
	g := renderCoreGrid(c)
	if got := testing.AllocsPerRun(20, func() { c.Render(g) }); got != 0 {
		t.Fatalf("Markdown preview allocated %v times per frame", got)
	}
}

func TestMarkdownPreviewSoftWrapAndScroll(t *testing.T) {
	path := filepath.Join(t.TempDir(), "LONG.md")
	content := strings.Join([]string{
		"123456789012345678901234567890",
		"- [ ] open task with a long description",
		"> quoted text that must wrap cleanly",
		"Hello **bold phrase wrapping** end",
		"```go",
		"\tfmt.Println(\"*literal*\")",
		"```",
	}, "\n") + "\n"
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
	// Width 20 => text limit 19, normal x=1 => tw=18; quote/list x=3 => tw=16.
	c.Resize(20, 16)
	keys(c, "<Space>m")

	g := renderCoreGrid(c)
	rows := strings.Split(gridText(g), "\n")
	// Row 0: first 18 chars of line 0; Row 1: remaining 12 chars.
	if got := strings.TrimSpace(rows[0]); got != "123456789012345678" {
		t.Fatalf("row 0 = %q, want %q", got, "123456789012345678")
	}
	if got := strings.TrimSpace(rows[1]); got != "901234567890" {
		t.Fatalf("row 1 = %q, want %q", got, "901234567890")
	}
	// Row 2: checklist open marker + first 16 chars; Row 3: hanging indent at col 3.
	if got := strings.TrimRight(rows[2], " "); got != " ☐ open task with a" {
		t.Fatalf("row 2 = %q, want %q", got, " ☐ open task with a")
	}
	if !strings.HasPrefix(rows[3], "   ") || strings.Contains(rows[3], "☐") {
		t.Fatalf("row 3 should have hanging indent without repeated marker: %q", rows[3])
	}
	// Blockquote repeats "│ " on wrapped continuation rows.
	quoteRows := 0
	for _, r := range rows {
		if strings.HasPrefix(r, " │ ") {
			quoteRows++
		}
	}
	if quoteRows < 2 {
		t.Fatalf("expected blockquote to wrap with repeated bar, got %d rows:\n%s", quoteRows, gridText(g))
	}
	// Inline bold style must continue onto the wrapped row.
	boldFound := false
	for y := 0; y < c.textRows(); y++ {
		if strings.Contains(rows[y], "wrapping") {
			idx := strings.Index(rows[y], "wrapping")
			if g.At(idx, y).Style.Attr&ui.Bold == 0 {
				t.Fatalf("wrapped bold text on row %d lost Bold attr: %q", y, rows[y])
			}
			boldFound = true
		}
	}
	if !boldFound {
		t.Fatalf("wrapped bold word not found:\n%s", gridText(g))
	}
	// Fenced code preserves literal asterisks and wraps instead of clipping.
	var compact strings.Builder
	for _, r := range rows[:c.textRows()] {
		compact.WriteString(strings.TrimSpace(r))
	}
	if !strings.Contains(compact.String(), `fmt.Println("*literal*")`) {
		t.Fatalf("fenced code content missing or mangled:\n%s", strings.Join(rows[:c.textRows()], "\n"))
	}

	// Scrolling down by 1 visual row on a single long paragraph reveals its tail.
	singlePath := filepath.Join(t.TempDir(), "SINGLE.md")
	longLine := strings.Repeat("abcdefghij", 10) + "TAIL\n"
	if err := os.WriteFile(singlePath, []byte(longLine), 0o640); err != nil {
		t.Fatal(err)
	}
	c2, err := New(cfg, singlePath)
	if err != nil {
		t.Fatal(err)
	}
	c2.Resize(20, 6) // 4 text rows; 104 chars at tw=18 => 6 visual rows
	keys(c2, "<Space>m")
	if strings.Contains(gridText(renderCoreGrid(c2)), "TAIL") {
		t.Fatal("TAIL should be below the initial 4-row viewport")
	}
	keys(c2, "jjjj")
	got := gridText(renderCoreGrid(c2))
	if !strings.Contains(got, "TAIL") {
		t.Fatalf("scrolling by visual rows did not reveal TAIL:\n%s", got)
	}
	if c2.markdownTop != 2 {
		t.Fatalf("markdownTop = %d, want clamped to 2", c2.markdownTop)
	}
}

func TestMarkdownPreviewSoftWrapNarrowPaneAndWideChars(t *testing.T) {
	path := filepath.Join(t.TempDir(), "WIDE.md")
	if err := os.WriteFile(path, []byte("a漢字b漢字c\n"), 0o640); err != nil {
		t.Fatal(err)
	}
	cfg := config.Default().Editor
	cfg.ToolStrip = false
	c, err := New(cfg, path)
	if err != nil {
		t.Fatal(err)
	}
	// Very narrow widths must wrap without panicking or clipping.
	for _, w := range []int{1, 2, 3, 6} {
		c.Resize(w, 8)
		if !c.markdownPreview {
			keys(c, "<Space>m")
		}
		renderCoreGrid(c)
	}
	// At width 6 (limit 5, x=1 => tw=4), "a漢字b漢字c" wraps across multiple rows with all runes intact.
	g := renderCoreGrid(c)
	var b strings.Builder
	for _, r := range strings.Split(gridText(g), "\n")[:c.textRows()] {
		b.WriteString(strings.TrimSpace(r))
	}
	if b.String() != "a漢字b漢字c" {
		t.Fatalf("wrapped wide text = %q, want %q", b.String(), "a漢字b漢字c")
	}
}

func TestMarkdownPreviewRejectsOtherFiles(t *testing.T) {
	c, _ := newCore(t, "package main\n")
	keys(c, "<Space>m")
	if c.markdownPreview {
		t.Fatal("preview opened for a Go file")
	}
	if msg, isErr := c.Message(); !isErr || !strings.Contains(msg, "Markdown") {
		t.Fatalf("message = %q, error = %v", msg, isErr)
	}
}

func TestMarkdownPreviewWordWrapBoundaries(t *testing.T) {
	path := filepath.Join(t.TempDir(), "WORDS.md")
	content := strings.Join([]string{
		"Привет мир-труд internal/core/wrap.go",
		"A **very bold** phrase",
		"```go",
		"    if err := check(a, b, c)",
		"```",
	}, "\n") + "\n"
	if err := os.WriteFile(path, []byte(content), 0o640); err != nil {
		t.Fatal(err)
	}
	cfg := config.Default().Editor
	cfg.ToolStrip = false
	c, err := New(cfg, path)
	if err != nil {
		t.Fatal(err)
	}
	// Width 18 => limit 17, x=1 => tw=16.
	c.Resize(18, 12)
	keys(c, "<Space>m")

	g := renderCoreGrid(c)
	rows := strings.Split(gridText(g), "\n")
	// Line 0 wraps by words and '/' without leading spaces on continuation rows.
	if got := strings.TrimRight(rows[0], " "); got != " Привет мир-труд" {
		t.Fatalf("row 0 = %q", got)
	}
	if got := strings.TrimRight(rows[1], " "); got != " internal/core/" {
		t.Fatalf("row 1 = %q", got)
	}
	if got := strings.TrimRight(rows[2], " "); got != " wrap.go" {
		t.Fatalf("row 2 = %q", got)
	}
	// Line 1: "A very bold" (11 visible chars; ** markers must not inflate width) fits on one row.
	if got := strings.TrimRight(rows[3], " "); got != " A very bold" {
		t.Fatalf("row 3 = %q, want %q", got, " A very bold")
	}
	if got := strings.TrimRight(rows[4], " "); got != " phrase" {
		t.Fatalf("row 4 = %q, want %q", got, " phrase")
	}
	// Code fence preserves indentation and applies breakindent on wrapped continuation rows.
	if got := strings.TrimRight(rows[6], " "); got != "     if err :=" {
		t.Fatalf("code row 0 = %q", got)
	}
	if got := strings.TrimRight(rows[7], " "); got != "     check(a, b," {
		t.Fatalf("code row 1 = %q", got)
	}
}

func renderCoreGrid(c *Core) *ui.Grid {
	g := &ui.Grid{}
	c.Render(g)
	return g
}
