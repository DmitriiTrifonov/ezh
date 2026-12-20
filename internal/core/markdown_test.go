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

// findTextCell locates the first occurrence of needle in the rendered grid and
// returns its cell (x, y). It handles multibyte runes by scanning grid cells.
func findTextCell(t *testing.T, g *ui.Grid, needle string) (int, int) {
	t.Helper()
	return findTextCellFrom(t, g, 0, needle)
}

func findTextCellFrom(t *testing.T, g *ui.Grid, minY int, needle string) (int, int) {
	t.Helper()
	want := []rune(needle)
	for y := minY; y < g.H; y++ {
		for x := 0; x < g.W; x++ {
			cx := x
			matched := true
			for _, wr := range want {
				if cx >= g.W || g.At(cx, y).Ch != wr {
					matched = false
					break
				}
				cx += max(ui.RuneWidth(wr), 1)
			}
			if matched {
				return x, y
			}
		}
	}
	t.Fatalf("text %q not found in grid:\n%s", needle, gridText(g))
	return -1, -1
}

func TestMarkdownPreviewTableRenderingAndAlignment(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "TABLES.md")
	content := strings.Join([]string{
		"| Name | Center | Num |",
		"| :--- | :---: | ---: |",
		"| **alpha** | `a | b` | 7 |",
		"| a\\|b | mid | 1234 |",
		"",
		"Col1 | Col2",
		"--- | ---",
		"x | y",
		"",
		"Paragraph before rule",
		"---",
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
	c.Resize(60, 24)
	keys(c, "<Space>m")

	g := renderCoreGrid(c)
	got := gridText(g)
	for _, want := range []string{"┌", "┬", "┐", "├", "┼", "┤", "└", "┴", "┘", "Name", "Center", "Num", "alpha", "a | b", "a|b", "1234", "Col1", "Col2"} {
		if !strings.Contains(got, want) {
			t.Fatalf("rendered table missing %q:\n%s", want, got)
		}
	}
	for _, unwanted := range []string{"| :---", "**alpha**", "`a | b`", "a\\|b"} {
		if strings.Contains(got, unwanted) {
			t.Fatalf("rendered table contains raw markup %q:\n%s", unwanted, got)
		}
	}

	// Verify header is bold.
	hx, hy := findTextCell(t, g, "Name")
	if g.At(hx, hy).Style.Attr&ui.Bold == 0 {
		t.Fatalf("table header cell is not bold at (%d,%d)", hx, hy)
	}

	// Verify right alignment: '7' ends at the same column as '4' in '1234'.
	x7, _ := findTextCell(t, g, "7")
	x1234, _ := findTextCell(t, g, "1234")
	if x7 != x1234+3 {
		t.Fatalf("right-aligned '7' at x=%d, expected x=%d (end of '1234' at %d):\n%s", x7, x1234+3, x1234, got)
	}

	// Verify center alignment: "mid" is centered in the 6-wide "Center" column.
	xCenter, _ := findTextCell(t, g, "Center")
	xMid, _ := findTextCell(t, g, "mid")
	if xMid != xCenter+1 {
		t.Fatalf("center-aligned 'mid' at x=%d, expected x=%d (header 'Center' at %d):\n%s", xMid, xCenter+1, xCenter, got)
	}

	// Verify standalone "Paragraph before rule\n---" is NOT turned into a table.
	_, ruleY := findTextCell(t, g, "Paragraph before rule")
	if strings.Contains(strings.Split(got, "\n")[ruleY+1], "┌") {
		t.Fatalf("horizontal rule after paragraph was misparsed as a table:\n%s", got)
	}
}

func TestMarkdownPreviewTableWrappingAndNarrowWidths(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "WRAP_TABLE.md")
	content := strings.Join([]string{
		"| # | Описание | Статус |",
		"|---|---|---|",
		"| 1 | Длинное описание с переносом слов | ✅ ок |",
		"| 2 | Вторая строка с 漢字 символами | готово |",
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

	// Very narrow widths must never panic.
	keys(c, "<Space>m")
	for _, w := range []int{1, 2, 4, 10, 20, 34} {
		c.Resize(w, 20)
		renderCoreGrid(c)
	}

	// At width 34, the middle column wraps while column '#' stays intact and
	// wrapped body rows get a horizontal divider between row 1 and row 2.
	c.Resize(34, 20)
	g := renderCoreGrid(c)
	got := gridText(g)
	if !strings.Contains(got, "│ 1 │") {
		t.Fatalf("narrow column '#' should stay intact with water-fill shrinking:\n%s", got)
	}
	if strings.Count(got, "┼") < 2 {
		t.Fatalf("expected row divider between wrapped body rows, got:\n%s", got)
	}
	for _, want := range []string{"Длинное", "переносом", "слов", "漢字", "готово"} {
		if !strings.Contains(got, want) {
			t.Fatalf("wrapped table missing %q:\n%s", want, got)
		}
	}
}

func TestMarkdownPreviewClickableRepoLinks(t *testing.T) {
	parent := t.TempDir()
	repo := filepath.Join(parent, "repo")
	if err := os.MkdirAll(filepath.Join(repo, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(repo, "docs"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(repo, "pkg", "sub"), 0o755); err != nil {
		t.Fatal(err)
	}

	outsideFile := filepath.Join(parent, "outside.txt")
	if err := os.WriteFile(outsideFile, []byte("secret\n"), 0o640); err != nil {
		t.Fatal(err)
	}
	helloPath := filepath.Join(repo, "pkg", "hello.go")
	if err := os.WriteFile(helloPath, []byte("package pkg\n\nfunc Hello() {}\n"), 0o640); err != nil {
		t.Fatal(err)
	}
	nestedPath := filepath.Join(repo, "pkg", "sub", "nested.go")
	if err := os.WriteFile(nestedPath, []byte("package sub\n"), 0o640); err != nil {
		t.Fatal(err)
	}
	spacePath := filepath.Join(repo, "docs", "with space.md")
	if err := os.WriteFile(spacePath, []byte("# Space Doc\n"), 0o640); err != nil {
		t.Fatal(err)
	}
	guidePath := filepath.Join(repo, "docs", "guide.md")
	guideContent := strings.Join([]string{
		"# Guide",
		"",
		"Root rel: [Nested](/pkg/sub/nested.go)",
		"Repo rel: [HelloRepo](pkg/hello.go)",
		"Encoded: [SpaceDoc](with%20space.md)",
		"Dir link: [PkgDir](../pkg)",
		"Outside: [Escape](../../outside.txt)",
		"Broken: [Missing](nope.go)",
		"",
		"filler 1",
		"filler 2",
		"filler 3",
		"filler 4",
		"filler 5",
		"",
		"## Details",
		"Reached details!",
	}, "\n") + "\n"
	if err := os.WriteFile(guidePath, []byte(guideContent), 0o640); err != nil {
		t.Fatal(err)
	}
	readmePath := filepath.Join(repo, "README.md")
	readmeContent := strings.Join([]string{
		"# Repo",
		"",
		"Open [Hello](pkg/hello.go) or [Line3](pkg/hello.go#L3) or [Line2Col5](pkg/hello.go:2:5).",
		"Read [Guide Details](docs/guide.md#details).",
	}, "\n") + "\n"
	if err := os.WriteFile(readmePath, []byte(readmeContent), 0o640); err != nil {
		t.Fatal(err)
	}

	cfg := config.Default().Editor
	cfg.ToolStrip = false
	c, err := New(cfg, readmePath)
	if err != nil {
		t.Fatal(err)
	}
	c.Resize(80, 14)
	keys(c, "<Space>m")

	g := renderCoreGrid(c)
	// Verify link is underlined and raw markdown syntax is hidden.
	lx, ly := findTextCell(t, g, "Hello")
	if g.At(lx, ly).Style.Attr&ui.Underline == 0 {
		t.Fatalf("link cell at (%d,%d) is not underlined", lx, ly)
	}
	if strings.Contains(gridText(g), "(pkg/hello.go)") {
		t.Fatalf("raw link destination leaked into preview:\n%s", gridText(g))
	}

	// Click [Hello](pkg/hello.go) -> opens pkg/hello.go in a tab.
	c.Mouse(Mouse{X: lx, Y: ly, Action: Press})
	if c.doc.Path != helloPath {
		t.Fatalf("after clicking Hello, doc.Path = %q, want %q", c.doc.Path, helloPath)
	}
	if c.markdownPreview {
		t.Fatal("opening Go file should not be in markdown preview")
	}

	// Switch back to README.md tab and click [Line3](pkg/hello.go#L3).
	c.switchTab(0)
	g = renderCoreGrid(c)
	lx, ly = findTextCell(t, g, "Line3")
	c.Mouse(Mouse{X: lx, Y: ly, Action: Press})
	if c.doc.Path != helloPath {
		t.Fatalf("after clicking Line3, doc.Path = %q, want %q", c.doc.Path, helloPath)
	}
	if gotLine := c.doc.ed.Text().String()[:c.primary().Head]; strings.Count(gotLine, "\n") != 2 {
		t.Fatalf("cursor not on 1-based line 3 after #L3 link, prefix=%q", gotLine)
	}

	// Switch back to README.md and click [Line2Col5](pkg/hello.go:2:5) (line 2 is empty, lands on line 2).
	c.switchTab(0)
	g = renderCoreGrid(c)
	lx, ly = findTextCell(t, g, "Line2Col5")
	c.Mouse(Mouse{X: lx, Y: ly, Action: Press})
	if gotLine := c.doc.ed.Text().String()[:c.primary().Head]; strings.Count(gotLine, "\n") != 1 {
		t.Fatalf("cursor not on 1-based line 2 after :2:5 link, prefix=%q", gotLine)
	}

	// Switch back to README.md and click [Guide Details](docs/guide.md#details).
	c.switchTab(0)
	g = renderCoreGrid(c)
	lx, ly = findTextCell(t, g, "Guide Details")
	c.Mouse(Mouse{X: lx, Y: ly, Action: Press})
	if c.doc.Path != guidePath {
		t.Fatalf("after clicking Guide Details, doc.Path = %q, want %q", c.doc.Path, guidePath)
	}
	if !c.markdownPreview {
		t.Fatal("newly opened .md link from preview should open in preview mode")
	}
	if c.markdownTop == 0 {
		t.Fatal("opening docs/guide.md#details did not scroll to #details")
	}
	if !strings.Contains(gridText(renderCoreGrid(c)), "Reached details!") {
		t.Fatalf("target section not visible after #details jump:\n%s", gridText(renderCoreGrid(c)))
	}

	// Scroll back to top of guide.md and test repo-root-relative, URL-escaped, outside, missing, and dir links.
	c.markdownTop = 0
	g = renderCoreGrid(c)

	// Outside repo link must be rejected.
	lx, ly = findTextCell(t, g, "Escape")
	c.Mouse(Mouse{X: lx, Y: ly, Action: Press})
	if c.doc.Path != guidePath {
		t.Fatalf("outside link unexpectedly opened %q", c.doc.Path)
	}
	if msg, isErr := c.Message(); !isErr || !strings.Contains(msg, "outside") {
		t.Fatalf("outside link message = (%q, err=%v), want outside error", msg, isErr)
	}

	// Missing file link must report not found.
	lx, ly = findTextCell(t, g, "Missing")
	c.Mouse(Mouse{X: lx, Y: ly, Action: Press})
	if msg, isErr := c.Message(); !isErr || !strings.Contains(msg, "not found") {
		t.Fatalf("missing link message = (%q, err=%v), want not found error", msg, isErr)
	}

	// Root-relative /pkg/sub/nested.go.
	lx, ly = findTextCell(t, g, "Nested")
	c.Mouse(Mouse{X: lx, Y: ly, Action: Press})
	if c.doc.Path != nestedPath {
		t.Fatalf("root-relative link opened %q, want %q", c.doc.Path, nestedPath)
	}

	// Back to guide.md -> URL-encoded with%20space.md.
	guideTab := -1
	for i, tab := range c.tabs {
		if tab.doc.Path == guidePath {
			guideTab = i
			break
		}
	}
	c.switchTab(guideTab)
	g = renderCoreGrid(c)
	lx, ly = findTextCell(t, g, "SpaceDoc")
	c.Mouse(Mouse{X: lx, Y: ly, Action: Press})
	if c.doc.Path != spacePath {
		t.Fatalf("URL-encoded link opened %q, want %q", c.doc.Path, spacePath)
	}

	// Back to guide.md -> directory link ../pkg opens Project tile.
	c.switchTab(guideTab)
	g = renderCoreGrid(c)
	lx, ly = findTextCell(t, g, "PkgDir")
	c.Mouse(Mouse{X: lx, Y: ly, Action: Press})
	if !c.projectOpen() {
		t.Fatal("clicking directory link did not open project tile")
	}
}

func TestMarkdownPreviewLinksInTablesWrappedRefsAndAnchors(t *testing.T) {
	repo := t.TempDir()
	if err := os.MkdirAll(filepath.Join(repo, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	fileA := filepath.Join(repo, "my_file_name.go")
	if err := os.WriteFile(fileA, []byte("package main\n"), 0o640); err != nil {
		t.Fatal(err)
	}
	fileB := filepath.Join(repo, "arch.md")
	if err := os.WriteFile(fileB, []byte("# Arch\n"), 0o640); err != nil {
		t.Fatal(err)
	}

	mdPath := filepath.Join(repo, "INDEX.md")
	content := strings.Join([]string{
		"# Index",
		"",
		"| Component | File |",
		"| --- | --- |",
		"| Core | [`my_file_name.go`](my_file_name.go) |",
		"",
		"A [very long wrapped link that continues onto next label](my_file_name.go) here.",
		"Reference [Architecture][arch] and [Jump](#target-section).",
		"Web [Go](https://en.wikipedia.org/wiki/Go_(programming_language)) <https://go.dev> https://example.org/docs.",
		"Identifier snake_case_ident stays intact.",
		"",
		"[arch]: arch.md",
		"",
		"pad 1",
		"pad 2",
		"pad 3",
		"pad 4",
		"pad 5",
		"pad 6",
		"",
		"## Target Section",
		"Found anchor!",
	}, "\n") + "\n"
	if err := os.WriteFile(mdPath, []byte(content), 0o640); err != nil {
		t.Fatal(err)
	}

	cfg := config.Default().Editor
	cfg.ToolStrip = false
	c, err := New(cfg, mdPath)
	if err != nil {
		t.Fatal(err)
	}
	c.Resize(40, 16)
	keys(c, "<Space>m")

	g := renderCoreGrid(c)
	got := gridText(g)
	// Reference definition line must be hidden.
	if strings.Contains(got, "[arch]:") {
		t.Fatalf("reference link definition should be hidden:\n%s", got)
	}
	// Snake_case identifier must preserve underscores (not treated as italic).
	if !strings.Contains(got, "snake_case_ident") || !strings.Contains(got, "my_file_name.go") {
		t.Fatalf("underscores inside identifiers were mangled:\n%s", got)
	}

	// Click link inside table cell.
	lx, ly := findTextCell(t, g, "my_file_name.go")
	if g.At(lx, ly).Style.Attr&ui.Underline == 0 {
		t.Fatalf("link inside table cell is not underlined at (%d,%d)", lx, ly)
	}
	// Right-click on the link must open context menu without opening the link!
	c.Mouse(Mouse{X: lx, Y: ly, Action: Context})
	if c.doc.Path != mdPath {
		t.Fatalf("right-click accidentally opened %q", c.doc.Path)
	}
	keys(c, "<Esc>") // close context menu

	// Left-click opens my_file_name.go.
	c.Mouse(Mouse{X: lx, Y: ly, Action: Press})
	if c.doc.Path != fileA {
		t.Fatalf("table cell link opened %q, want %q", c.doc.Path, fileA)
	}

	// Back to INDEX.md -> click the SECOND wrapped line of "very long wrapped link label".
	c.switchTab(0)
	g = renderCoreGrid(c)
	lx, ly = findTextCell(t, g, "label")
	c.Mouse(Mouse{X: lx, Y: ly, Action: Press})
	if c.doc.Path != fileA {
		t.Fatalf("wrapped link continuation click opened %q, want %q", c.doc.Path, fileA)
	}

	// Back to INDEX.md -> click reference link [Architecture][arch].
	c.switchTab(0)
	g = renderCoreGrid(c)
	lx, ly = findTextCell(t, g, "Architecture")
	c.Mouse(Mouse{X: lx, Y: ly, Action: Press})
	if c.doc.Path != fileB {
		t.Fatalf("reference link opened %q, want %q", c.doc.Path, fileB)
	}

	// Back to INDEX.md -> click external URLs and verify TakeOpenURL.
	c.switchTab(0)
	g = renderCoreGrid(c)
	lx, ly = findTextCell(t, g, "Go")
	c.Mouse(Mouse{X: lx, Y: ly, Action: Press})
	if u, ok := c.TakeOpenURL(); !ok || u != "https://en.wikipedia.org/wiki/Go_(programming_language)" {
		t.Fatalf("external balanced-paren URL = (%q, %v)", u, ok)
	}
	lx, ly = findTextCell(t, g, "https://go.dev")
	c.Mouse(Mouse{X: lx, Y: ly, Action: Press})
	if u, ok := c.TakeOpenURL(); !ok || u != "https://go.dev" {
		t.Fatalf("autolink URL = (%q, %v)", u, ok)
	}
	lx, ly = findTextCell(t, g, "example.org/docs")
	c.Mouse(Mouse{X: lx, Y: ly, Action: Press})
	if u, ok := c.TakeOpenURL(); !ok || u != "https://example.org/docs" {
		t.Fatalf("bare URL = (%q, %v)", u, ok)
	}

	// Click same-document anchor [Jump](#target-section).
	lx, ly = findTextCell(t, g, "Jump")
	c.Mouse(Mouse{X: lx, Y: ly, Action: Press})
	if !strings.Contains(gridText(renderCoreGrid(c)), "Found anchor!") {
		t.Fatalf("same-doc anchor jump did not show target section:\n%s", gridText(renderCoreGrid(c)))
	}

	// Keyboard link cycling: Tab selects first link (my_file_name.go) with Reverse attr, Enter opens it.
	c.markdownTop = 0
	keys(c, "<Tab>")
	g = renderCoreGrid(c)
	lx, ly = findTextCellFrom(t, g, c.tabRows(), "my_file_name.go")
	if g.At(lx, ly).Style.Attr&ui.Reverse == 0 {
		t.Fatalf("Tab-focused link is not highlighted with Reverse at (%d,%d)", lx, ly)
	}
	keys(c, "<CR>")
	if c.doc.Path != fileA {
		t.Fatalf("Enter on focused link opened %q, want %q", c.doc.Path, fileA)
	}
}

func TestMarkdownPreviewTableAndLinksRenderDoesNotAllocate(t *testing.T) {
	dir := t.TempDir()
	path1 := filepath.Join(dir, "ONE.md")
	path2 := filepath.Join(dir, "TWO.md")
	doc := strings.Join([]string{
		"# Title",
		"",
		"| # | Name | Link |",
		"| :---: | :--- | ---: |",
		"| 1 | **bold** cell wrapping text | [two](TWO.md) |",
		"| 2 | `code` cell | https://example.com |",
		"",
		"See [ref][r] and <https://go.dev>.",
		"[r]: ONE.md",
	}, "\n") + "\n"
	if err := os.WriteFile(path1, []byte(doc), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path2, []byte(doc), 0o640); err != nil {
		t.Fatal(err)
	}
	cfg := config.Default().Editor
	cfg.ToolStrip = false
	c, err := New(cfg, path1)
	if err != nil {
		t.Fatal(err)
	}
	c.Resize(60, 16)
	keys(c, "<Space>m")
	g := renderCoreGrid(c)
	if got := testing.AllocsPerRun(20, func() { c.Render(g) }); got != 0 {
		t.Fatalf("Markdown preview with tables/links allocated %v times per frame", got)
	}

	// Also verify 0 allocations per frame with two Markdown previews in a vertical split!
	if err := c.openSplit(path2); err != nil {
		t.Fatal(err)
	}
	keys(c, "<Space>m")
	g = renderCoreGrid(c)
	if got := testing.AllocsPerRun(20, func() { c.Render(g) }); got != 0 {
		t.Fatalf("split Markdown preview with tables/links allocated %v times per frame", got)
	}
}

func TestMarkdownPreviewArchitectureDocNoPanicNoAlloc(t *testing.T) {
	archPath := filepath.Join("..", "..", "docs", "ARCHITECTURE.md")
	if _, err := os.Stat(archPath); err != nil {
		t.Skip("docs/ARCHITECTURE.md not found")
	}
	cfg := config.Default().Editor
	cfg.ToolStrip = false
	c, err := New(cfg, archPath)
	if err != nil {
		t.Fatal(err)
	}
	keys(c, "<Space>m")
	for _, w := range []int{100, 60, 30} {
		c.Resize(w, 24)
		g := renderCoreGrid(c)
		if !strings.Contains(gridText(g), "┌") || !strings.Contains(gridText(g), "│") {
			t.Fatalf("ARCHITECTURE.md at width %d did not render table borders:\n%s", w, gridText(g))
		}
		if got := testing.AllocsPerRun(10, func() { c.Render(g) }); got != 0 {
			t.Fatalf("ARCHITECTURE.md preview at width %d allocated %v times per frame", w, got)
		}
	}
}
