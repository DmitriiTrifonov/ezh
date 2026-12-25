package core

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DmitriiTrifonov/ezh/internal/ui"
)

// openDirtySecond opens second.txt next to the first file, appends "!"
// to its line and returns the second file's path.
func openDirtySecond(t *testing.T, c *Core) string {
	t.Helper()
	second := filepath.Join(filepath.Dir(c.doc.Path), "second.txt")
	if err := os.WriteFile(second, []byte("two\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := c.Open(second); err != nil {
		t.Fatal(err)
	}
	keys(c, "A!")
	return second
}

// clickTabClose renders (to populate tabHits) and clicks × on tab index.
// tabHits holds only the visible tabs, so the hit is found by tab index.
func clickTabClose(t *testing.T, c *Core, index int) {
	t.Helper()
	rows(c)
	for _, hit := range c.tabHits {
		if hit.index == index {
			c.Mouse(Mouse{X: hit.closeStart, Y: 0, Action: Press})
			return
		}
	}
	t.Fatalf("tab %d has no rendered × button", index)
}

func TestClosePromptSaveOnEnter(t *testing.T) {
	c, first := newCore(t, "one\n")
	second := openDirtySecond(t, c)
	clickTabClose(t, c, 1)
	if !c.ClosePromptActive() {
		t.Fatal("prompt did not open")
	}
	c.Key("<CR>")
	if c.ClosePromptActive() {
		t.Fatal("prompt still open after Enter")
	}
	if len(c.tabs) != 1 || c.doc.Path != first {
		t.Fatalf("after Save: %d tabs, active %q", len(c.tabs), c.doc.Path)
	}
	if got := readFile(t, second); got != "two!\n" {
		t.Fatalf("saved content = %q, want %q", got, "two!\n")
	}
}

func TestClosePromptDiscardOnDownEnter(t *testing.T) {
	c, first := newCore(t, "one\n")
	second := openDirtySecond(t, c)
	clickTabClose(t, c, 1)
	c.Key("<Down>")
	c.Key("<CR>")
	if len(c.tabs) != 1 || c.doc.Path != first {
		t.Fatalf("after Discard: %d tabs, active %q", len(c.tabs), c.doc.Path)
	}
	if got := readFile(t, second); got != "two\n" {
		t.Fatalf("discarded file changed: %q", got)
	}
}

func TestClosePromptTabCyclesAndCtrlCCancels(t *testing.T) {
	c, _ := newCore(t, "one\n")
	openDirtySecond(t, c)
	clickTabClose(t, c, 1)
	c.Key("<Tab>")
	c.Key("<Tab>")
	if c.closePrompt.selected != 2 {
		t.Fatalf("Tab cycling selected %d, want 2", c.closePrompt.selected)
	}
	c.Key("<C-c>")
	if c.ClosePromptActive() || len(c.tabs) != 2 || !c.doc.Dirty() {
		t.Fatalf("Ctrl-c did not cancel: active=%v tabs=%d dirty=%v", c.ClosePromptActive(), len(c.tabs), c.doc.Dirty())
	}
}

func TestClosePromptMouseClickDiscard(t *testing.T) {
	c, first := newCore(t, "one\n")
	second := openDirtySecond(t, c)
	clickTabClose(t, c, 1)
	rows(c) // populate opt*Y
	if c.closePrompt.opt1Y < 0 {
		t.Fatal("discard row was not rendered")
	}
	c.Mouse(Mouse{X: c.closePrompt.x + 2, Y: c.closePrompt.opt1Y, Action: Press})
	if len(c.tabs) != 1 || c.doc.Path != first {
		t.Fatalf("mouse Discard: %d tabs, active %q", len(c.tabs), c.doc.Path)
	}
	if got := readFile(t, second); got != "two\n" {
		t.Fatalf("discarded file changed: %q", got)
	}
}

func TestClosePromptMouseOutsideCancels(t *testing.T) {
	c, _ := newCore(t, "one\n")
	openDirtySecond(t, c)
	clickTabClose(t, c, 1)
	rows(c)
	c.Mouse(Mouse{X: 0, Y: c.h - 1, Action: Press})
	if c.ClosePromptActive() || len(c.tabs) != 2 {
		t.Fatalf("click outside: active=%v tabs=%d", c.ClosePromptActive(), len(c.tabs))
	}
}

func TestClosePromptMiddleClick(t *testing.T) {
	c, _ := newCore(t, "one\n")
	openDirtySecond(t, c)
	rows(c)
	c.Mouse(Mouse{X: c.tabHits[1].start, Y: 0, Action: Middle})
	if !c.ClosePromptActive() || len(c.tabs) != 2 {
		t.Fatalf("middle click: active=%v tabs=%d", c.ClosePromptActive(), len(c.tabs))
	}
	c.Key("<CR>") // Save
	if len(c.tabs) != 1 {
		t.Fatalf("after middle-click Save: %d tabs", len(c.tabs))
	}
}

func TestClosePromptTabcloseCommand(t *testing.T) {
	c, _ := newCore(t, "one\n")
	second := openDirtySecond(t, c)
	keys(c, "<Esc>:tabclose<CR>")
	if !c.ClosePromptActive() {
		t.Fatal(":tabclose on a dirty tab did not open the prompt")
	}
	c.Key("<CR>")
	if len(c.tabs) != 1 {
		t.Fatalf("after :tabclose Save: %d tabs", len(c.tabs))
	}
	if got := readFile(t, second); got != "two!\n" {
		t.Fatalf("saved content = %q", got)
	}
}

func TestTabcloseBangSkipsPrompt(t *testing.T) {
	c, _ := newCore(t, "one\n")
	second := openDirtySecond(t, c)
	keys(c, "<Esc>:tabclose!<CR>")
	if c.ClosePromptActive() || len(c.tabs) != 1 {
		t.Fatalf("bang: active=%v tabs=%d", c.ClosePromptActive(), len(c.tabs))
	}
	if got := readFile(t, second); got != "two\n" {
		t.Fatalf("bang discarded file changed: %q", got)
	}
}

func TestClosePromptSaveRecreatesDeletedFile(t *testing.T) {
	c, _ := newCore(t, "one\n")
	second := openDirtySecond(t, c)
	if err := os.Remove(second); err != nil {
		t.Fatal(err)
	}
	c.DiskChangedPath(second)
	clickTabClose(t, c, 1)
	if !c.ClosePromptActive() {
		t.Fatal("prompt did not open for deleted dirty tab")
	}
	c.Key("<CR>")
	if len(c.tabs) != 1 {
		t.Fatalf("after Save: %d tabs", len(c.tabs))
	}
	if got := readFile(t, second); got != "two!\n" {
		t.Fatalf("recreated file = %q, want %q", got, "two!\n")
	}
}

func TestClosePromptDiscardDeletedFileKeepsItAbsent(t *testing.T) {
	c, _ := newCore(t, "one\n")
	second := openDirtySecond(t, c)
	if err := os.Remove(second); err != nil {
		t.Fatal(err)
	}
	c.DiskChangedPath(second)
	clickTabClose(t, c, 1)
	c.Key("<Down>")
	c.Key("<CR>")
	if len(c.tabs) != 1 {
		t.Fatalf("after Discard: %d tabs", len(c.tabs))
	}
	if _, err := os.Stat(second); !os.IsNotExist(err) {
		t.Fatalf("discarded deleted file exists (err=%v)", err)
	}
}

func TestClosePromptSaveInactiveTabKeepsActiveTab(t *testing.T) {
	c, first := newCore(t, "one\n")
	second := openDirtySecond(t, c)
	third := filepath.Join(filepath.Dir(first), "third.txt")
	if err := os.WriteFile(third, []byte("three\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := c.Open(third); err != nil {
		t.Fatal(err)
	}
	clickTabClose(t, c, 1) // dirty second, active is third
	if !c.ClosePromptActive() {
		t.Fatal("prompt did not open for inactive tab")
	}
	c.Key("<CR>")
	if len(c.tabs) != 2 || c.doc.Path != third {
		t.Fatalf("after inactive Save: %d tabs, active %q", len(c.tabs), c.doc.Path)
	}
	if got := readFile(t, second); got != "two!\n" {
		t.Fatalf("inactive tab saved as %q", got)
	}
}

func TestClosePromptNoSaveForScratch(t *testing.T) {
	c, _ := newCore(t, "one\n")
	if err := c.Open(""); err != nil {
		t.Fatal(err)
	}
	keys(c, "ihello")
	if !c.doc.Dirty() || c.doc.Path != "" {
		t.Fatalf("scratch not dirty: path=%q dirty=%v", c.doc.Path, c.doc.Dirty())
	}
	clickTabClose(t, c, 1)
	if !c.ClosePromptActive() || c.closePrompt.canSave || c.closePrompt.optionCount() != 2 {
		t.Fatalf("scratch prompt: active=%v canSave=%v options=%d", c.ClosePromptActive(), c.closePrompt.canSave, c.closePrompt.optionCount())
	}
	g := renderCoreGrid(c)
	if got := gridText(g); strings.Contains(got, "Save and close") {
		t.Fatalf("scratch prompt offers Save:\n%s", got)
	}
	c.Key("<CR>") // position 0 is Discard for scratch
	if len(c.tabs) != 1 {
		t.Fatalf("after scratch Discard: %d tabs", len(c.tabs))
	}
}

func TestClosePromptNoSaveOnConflict(t *testing.T) {
	c, _ := newCore(t, "one\n")
	second := openDirtySecond(t, c)
	if err := os.WriteFile(second, []byte("disk version\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	c.DiskChangedPath(second)
	if !c.doc.conflict {
		t.Fatal("expected a disk conflict")
	}
	clickTabClose(t, c, 1)
	if !c.ClosePromptActive() || c.closePrompt.canSave {
		t.Fatalf("conflict prompt: active=%v canSave=%v", c.ClosePromptActive(), c.closePrompt.canSave)
	}
	g := renderCoreGrid(c)
	if got := gridText(g); strings.Contains(got, "Save and close") {
		t.Fatalf("conflict prompt offers Save:\n%s", got)
	}
	c.Key("<CR>") // position 0 is Discard
	if len(c.tabs) != 1 {
		t.Fatalf("after conflict Discard: %d tabs", len(c.tabs))
	}
	if got := readFile(t, second); got != "disk version\n" {
		t.Fatalf("disk version overwritten: %q", got)
	}
}

func TestClosePromptKeysAreIntercepted(t *testing.T) {
	c, _ := newCore(t, "one\n")
	openDirtySecond(t, c)
	clickTabClose(t, c, 1)
	before := text(c)
	keys(c, "ixyz")
	if text(c) != before || !c.ClosePromptActive() {
		t.Fatalf("prompt leaked keys: text=%q active=%v", text(c), c.ClosePromptActive())
	}
	c.Key("<Esc>")
	if text(c) != before {
		t.Fatalf("Esc changed text: %q", text(c))
	}
}

func TestClosePromptRenderDoesNotAllocate(t *testing.T) {
	c, _ := newCore(t, "one\n")
	openDirtySecond(t, c)
	clickTabClose(t, c, 1)
	if !c.ClosePromptActive() {
		t.Fatal("prompt did not open")
	}
	g := &ui.Grid{}
	if allocs := testing.AllocsPerRun(20, func() { c.Render(g) }); allocs != 0 {
		t.Fatalf("rendering the close prompt allocates %v per run", allocs)
	}
}
