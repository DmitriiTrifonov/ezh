package core

import (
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
