package core

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTabsKeepIndependentState(t *testing.T) {
	c, first := newCore(t, "one\ntwo\n")
	second := filepath.Join(filepath.Dir(first), "second.go")
	if err := os.WriteFile(second, []byte("package second\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	keys(c, "j")
	if err := c.Open(second); err != nil {
		t.Fatal(err)
	}
	if len(c.tabs) != 2 || c.doc.Path != second {
		t.Fatalf("open tabs: %d, active %q", len(c.tabs), c.doc.Path)
	}
	keys(c, "Aedited<Esc>")
	c.nextTab(1)
	if c.doc.Path != first || head(c) != 4 {
		t.Fatalf("first tab state: path %q, head %d", c.doc.Path, head(c))
	}
	c.nextTab(1)
	if c.doc.Path != second || !strings.Contains(text(c), "edited") {
		t.Fatalf("second tab state: %q", text(c))
	}
	lines, _ := rows(c)
	if !strings.Contains(lines[0], "1:main.go") || !strings.Contains(lines[0], "2:second.go [+]") {
		t.Fatalf("tab line %q", lines[0])
	}
}

func TestBackgroundBufferAPIAndReload(t *testing.T) {
	c, first := newCore(t, "first\n")
	second := filepath.Join(filepath.Dir(first), "second.txt")
	if err := os.WriteFile(second, []byte("second\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := c.Open(second); err != nil {
		t.Fatal(err)
	}
	c.nextTab(1)

	info, before, err := c.BufferTextPath(second)
	if err != nil || before != "second\n" {
		t.Fatalf("background read: %+v %q %v", info, before, err)
	}
	after, err := c.EditAtPath(second, info.Version, 0, 0, "// agent\n", AuthorAgent)
	if err != nil || after.Version != info.Version+1 {
		t.Fatalf("background edit: %+v %v", after, err)
	}
	if c.doc.Path != first || text(c) != "first\n" {
		t.Fatal("background edit changed the active tab")
	}
	if _, _, err := c.SaveBufferPath(second); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, second); got != "// agent\nsecond\n" {
		t.Fatalf("background save %q", got)
	}
	if err := os.WriteFile(second, []byte("external\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	c.DiskChangedPath(second)
	_, got, err := c.BufferTextPath(second)
	if err != nil || got != "external\n" {
		t.Fatalf("background reload %q %v", got, err)
	}
}

func TestTabKeys(t *testing.T) {
	for _, km := range []string{"vim", "select"} {
		t.Run(km, func(t *testing.T) {
			c, first := newCore(t, "one\ntwo\nthree\n")
			if err := c.SetKeys(km); err != nil {
				t.Fatal(err)
			}
			second := filepath.Join(filepath.Dir(first), "second.txt")
			if err := os.WriteFile(second, []byte("two\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			if err := c.Open(second); err != nil {
				t.Fatal(err)
			}
			keys(c, "gT")
			if c.doc.Path != first {
				t.Fatalf("gT selected %q, want %q", c.doc.Path, first)
			}
			keys(c, "gt")
			if c.doc.Path != second {
				t.Fatalf("gt selected %q, want %q", c.doc.Path, second)
			}
			// The Russian layout types the same physical keys.
			keys(c, "пе")
			if c.doc.Path != first {
				t.Fatalf("пе selected %q, want %q", c.doc.Path, first)
			}
			keys(c, "пЕ")
			if c.doc.Path != second {
				t.Fatalf("пЕ selected %q, want %q", c.doc.Path, second)
			}
			if km == "vim" {
				// g with any other key is still a normal prefix: gg is a motion.
				keys(c, "G")
				keys(c, "gg")
				if head(c) != 0 {
					t.Fatalf("gg moved to %d, want the first line", head(c))
				}
			}
		})
	}
}

func TestClickCancelsTabPrefix(t *testing.T) {
	c, first := newCore(t, "one\n")
	second := filepath.Join(filepath.Dir(first), "second.txt")
	if err := os.WriteFile(second, []byte("two\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := c.Open(second); err != nil {
		t.Fatal(err)
	}
	rows(c)
	hit := c.tabHits[0]
	keys(c, "g")
	c.Mouse(Mouse{X: hit.start, Y: 0, Action: Press})
	if c.doc.Path != first {
		t.Fatalf("click selected %q", c.doc.Path)
	}
	keys(c, "t")
	if !c.km.Pending() || c.doc.Path != first {
		t.Fatalf("t after a click: pending %v, tab %q", c.km.Pending(), c.doc.Path)
	}
}

func TestTabMouseAndDirtyClose(t *testing.T) {
	c, first := newCore(t, "one\n")
	second := filepath.Join(filepath.Dir(first), "second.txt")
	if err := os.WriteFile(second, []byte("two\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := c.Open(second); err != nil {
		t.Fatal(err)
	}
	rows(c)
	hit := c.tabHits[0]
	c.Mouse(Mouse{X: hit.start, Y: 0, Action: Press})
	if c.doc.Path != first {
		t.Fatalf("tab click selected %q", c.doc.Path)
	}
	keys(c, "x")
	c.closeTab(false)
	if len(c.tabs) != 2 || c.doc.Path != first {
		t.Fatal("dirty tab was closed")
	}
	c.closeTab(true)
	if len(c.tabs) != 1 || c.doc.Path != second {
		t.Fatalf("force close left %d tabs, active %q", len(c.tabs), c.doc.Path)
	}
}

func TestTabCloseButtonClosesTab(t *testing.T) {
	c, first := newCore(t, "one\n")
	second := filepath.Join(filepath.Dir(first), "second.txt")
	if err := os.WriteFile(second, []byte("two\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := c.Open(second); err != nil {
		t.Fatal(err)
	}
	lines, _ := rows(c)
	if !strings.Contains(lines[0], "×") {
		t.Fatalf("tab strip has no close button: %q", lines[0])
	}
	hit := c.tabHits[0]
	if _, ok := c.tabCloseAt(hit.closeStart, 0); !ok {
		t.Fatalf("tabCloseAt missed the button at %d", hit.closeStart)
	}
	c.Mouse(Mouse{X: hit.closeStart, Y: 0, Action: Press})
	if len(c.tabs) != 1 || c.doc.Path != second {
		t.Fatalf("close left %d tabs, active %q", len(c.tabs), c.doc.Path)
	}
}

func TestTabCloseButtonOpensPromptForDirtyTab(t *testing.T) {
	c, first := newCore(t, "one\n")
	second := filepath.Join(filepath.Dir(first), "second.txt")
	if err := os.WriteFile(second, []byte("two\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := c.Open(second); err != nil {
		t.Fatal(err)
	}
	keys(c, "A!")
	lines, _ := rows(c)
	if !strings.Contains(lines[0], "second.txt [+]") {
		t.Fatalf("dirty marker missing: %q", lines[0])
	}
	hit := c.tabHits[1]
	c.Mouse(Mouse{X: hit.closeStart, Y: 0, Action: Press})
	if len(c.tabs) != 2 {
		t.Fatal("a dirty tab was closed by its × button")
	}
	if !c.ClosePromptActive() {
		t.Fatal("× on a dirty tab did not open the close prompt")
	}
	g := renderCoreGrid(c)
	if got := gridText(g); !strings.Contains(got, "Save and close") || !strings.Contains(got, "Discard and close") {
		t.Fatalf("close prompt is not visible:\n%s", got)
	}
	c.Key("<Esc>")
	if c.ClosePromptActive() || len(c.tabs) != 2 {
		t.Fatal("Esc did not cancel the close prompt")
	}
}

func TestTabMiddleClickCloses(t *testing.T) {
	c, first := newCore(t, "one\n")
	second := filepath.Join(filepath.Dir(first), "second.txt")
	if err := os.WriteFile(second, []byte("two\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := c.Open(second); err != nil {
		t.Fatal(err)
	}
	rows(c)
	hit := c.tabHits[0]
	c.Mouse(Mouse{X: hit.start, Y: 0, Action: Middle})
	if len(c.tabs) != 1 || c.doc.Path != second {
		t.Fatalf("middle click left %d tabs, active %q", len(c.tabs), c.doc.Path)
	}
}

func TestTabMouseClosesDeletedFile(t *testing.T) {
	c, first := newCore(t, "one\n")
	second := filepath.Join(filepath.Dir(first), "second.txt")
	if err := os.WriteFile(second, []byte("two\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := c.Open(second); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(second); err != nil {
		t.Fatal(err)
	}
	c.DiskChangedPath(second)
	if !c.doc.Dirty() {
		t.Fatal("a deleted file must count as unsaved")
	}
	rows(c)
	hit := c.tabHits[1]
	c.Mouse(Mouse{X: hit.start, Y: 0, Action: Middle})
	if len(c.tabs) != 1 || c.doc.Path != first {
		t.Fatalf("middle click left %d tabs, active %q", len(c.tabs), c.doc.Path)
	}

	third := filepath.Join(filepath.Dir(first), "third.txt")
	if err := os.WriteFile(third, []byte("three\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := c.Open(third); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(third); err != nil {
		t.Fatal(err)
	}
	c.DiskChangedPath(third)
	rows(c)
	hit = c.tabHits[1]
	c.Mouse(Mouse{X: hit.closeStart, Y: 0, Action: Press})
	if len(c.tabs) != 1 || c.doc.Path != first {
		t.Fatalf("× click left %d tabs, active %q", len(c.tabs), c.doc.Path)
	}
}

func TestTabcloseAcceptsDeletedFile(t *testing.T) {
	c, first := newCore(t, "one\n")
	second := filepath.Join(filepath.Dir(first), "second.txt")
	if err := os.WriteFile(second, []byte("two\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := c.Open(second); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(second); err != nil {
		t.Fatal(err)
	}
	c.DiskChangedPath(second)
	keys(c, ":tabclose<CR>")
	if len(c.tabs) != 1 || c.doc.Path != first {
		t.Fatalf(":tabclose left %d tabs, active %q", len(c.tabs), c.doc.Path)
	}
}

func TestTabCloseOpensPromptForDeletedFileWithEdits(t *testing.T) {
	c, _ := newCore(t, "one\n")
	second := filepath.Join(filepath.Dir(c.doc.Path), "second.txt")
	if err := os.WriteFile(second, []byte("two\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := c.Open(second); err != nil {
		t.Fatal(err)
	}
	keys(c, "Aedited")
	if err := os.Remove(second); err != nil {
		t.Fatal(err)
	}
	c.DiskChangedPath(second)
	rows(c)
	hit := c.tabHits[1]
	c.Mouse(Mouse{X: hit.closeStart, Y: 0, Action: Press})
	if len(c.tabs) != 2 {
		t.Fatal("a deleted tab with unsaved edits was closed by its × button")
	}
	if !c.ClosePromptActive() {
		t.Fatal("× on a deleted dirty tab did not open the close prompt")
	}
	g := renderCoreGrid(c)
	if got := gridText(g); !strings.Contains(got, "deleted on disk") {
		t.Fatalf("close prompt does not mention the deletion:\n%s", got)
	}
}

func TestTabsScrollToKeepActiveVisible(t *testing.T) {
	c, first := newCore(t, "one\n")
	dir := filepath.Dir(first)
	for i := 0; i < 20; i++ {
		path := filepath.Join(dir, fmt.Sprintf("file%02d.txt", i))
		if err := os.WriteFile(path, []byte("x\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := c.Open(path); err != nil {
			t.Fatal(err)
		}
	}
	lines, _ := rows(c)
	if !strings.Contains(lines[0], "file19.txt") {
		t.Fatalf("active tab is not visible: %q", lines[0])
	}
	visible := false
	for _, hit := range c.tabHits {
		if hit.index == c.activeTab {
			visible = true
		}
	}
	if !visible {
		t.Fatalf("active tab has no hit range: %#v", c.tabHits)
	}
}

func TestTabStripBackfillsAfterClosingScrolledTab(t *testing.T) {
	c, first := newCore(t, "one\n")
	dir := filepath.Dir(first)
	for i := 0; i < 8; i++ {
		path := filepath.Join(dir, fmt.Sprintf("file%02d.txt", i))
		if err := os.WriteFile(path, []byte("x\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := c.Open(path); err != nil {
			t.Fatal(err)
		}
	}
	rows(c)
	c.closeTab(false)
	lines, _ := rows(c)
	if len(c.tabHits) < 2 {
		t.Fatalf("only the active tab remains visible after close: %q, hits=%#v", lines[0], c.tabHits)
	}
	for len(c.tabs) > 2 {
		c.closeTab(false)
	}
	lines, _ = rows(c)
	if c.tabTop != 0 || len(c.tabHits) != 2 {
		t.Fatalf("remaining tabs were not returned to the bar: top=%d hits=%#v line=%q", c.tabTop, c.tabHits, lines[0])
	}
	for _, tab := range c.tabs {
		if !strings.Contains(lines[0], tab.doc.short()) {
			t.Errorf("remaining tab %q is not visible: %q", tab.doc.short(), lines[0])
		}
	}
}
