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
	keys(c, "<Space>m")
	g := renderCoreGrid(c)
	if got := testing.AllocsPerRun(20, func() { c.Render(g) }); got != 0 {
		t.Fatalf("Markdown preview allocated %v times per frame", got)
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

func renderCoreGrid(c *Core) *ui.Grid {
	g := &ui.Grid{}
	c.Render(g)
	return g
}
