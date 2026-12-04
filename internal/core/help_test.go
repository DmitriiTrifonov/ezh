package core

import (
	"strings"
	"testing"

	"github.com/DmitriiTrifonov/ezh/internal/edit"
)

func TestHelpOpensScratchTab(t *testing.T) {
	c, path := newCore(t, "package main\n")
	keys(c, ":help<CR>")
	if len(c.tabs) != 2 || c.doc.Name != "[help]" {
		t.Fatalf("tabs=%d name=%q", len(c.tabs), c.doc.Name)
	}
	if c.doc.Dirty() {
		t.Fatal("a fresh help buffer is dirty")
	}
	if !strings.Contains(text(c), "ezh help") || !strings.Contains(text(c), "Language servers") {
		t.Fatalf("help text is missing sections: %q", text(c)[:min(len(text(c)), 200)])
	}
	// Opening help again reuses the tab instead of piling up scratch buffers.
	keys(c, ":help<CR>")
	if len(c.tabs) != 2 {
		t.Fatalf("repeated :help made %d tabs", len(c.tabs))
	}
	keys(c, ":q<CR>")
	if len(c.tabs) != 1 || c.doc.Path != path || c.Quit() {
		t.Fatalf("closing help: tabs=%d path=%q quit=%v", len(c.tabs), c.doc.Path, c.Quit())
	}
}

func TestHelpTopicAndKeys(t *testing.T) {
	c, _ := newCore(t, "one\n")
	keys(c, " ?")
	if c.palette.kind != paletteHelp {
		t.Fatalf("Space ? opened palette kind %v, want quick help", c.palette.kind)
	}
	lines, _ := rows(c)
	if !strings.Contains(strings.Join(lines, "\n"), "Quick Reference") {
		t.Fatal("quick help is not rendered")
	}
	keys(c, "<Esc>")
	keys(c, ":help lsp<CR>")
	line := edit.LineOf(c.text(), head(c))
	found := false
	for l := max(line-1, 0); l <= min(line+1, edit.LastLine(c.text())); l++ {
		start, _ := c.text().LineStart(l)
		end, _ := c.text().LineEnd(l)
		if strings.Contains(string(c.text().Slice(start, end)), "Language servers") {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf(":help lsp did not jump to the language section (line %d)", line)
	}
}

func TestF1OpensQuickHelp(t *testing.T) {
	c, _ := newCore(t, "one\n")
	c.Key("<F1>")
	if c.palette.kind != paletteHelp {
		t.Fatalf("F1 opened palette kind %v, want quick help", c.palette.kind)
	}
	keys(c, "def")
	if len(c.palette.items) == 0 {
		t.Fatal("quick help does not filter descriptions")
	}
	keys(c, "<CR>")
	if c.palette.kind != 0 {
		t.Fatal("Enter did not close quick help")
	}
}
