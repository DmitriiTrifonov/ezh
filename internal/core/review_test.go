package core

import (
	"strings"
	"testing"

	"github.com/DmitriiTrifonov/ezh/internal/term"
	"github.com/DmitriiTrifonov/ezh/internal/ui"
)

func TestSelectionUsesExclusiveByteOffsets(t *testing.T) {
	c, path := newCore(t, "αβ\nsecond\n")
	got := c.Selection()
	if got.FilePath != path || !got.IsEmpty || got.Start != (Position{}) || got.End != (Position{}) {
		t.Fatalf("collapsed selection: %+v", got)
	}

	keys(c, "vl")
	got = c.Selection()
	if got.Text != "αβ" || got.IsEmpty {
		t.Fatalf("selected text: %+v", got)
	}
	if got.Start != (Position{}) || got.End != (Position{Line: 0, Character: 4}) {
		t.Fatalf("selection offsets: %+v", got)
	}
}

func TestReviewAcceptSavesDirtyBuffer(t *testing.T) {
	c, path := newCore(t, "old\n")
	keys(c, "A!<Esc>")
	_, version := c.BufferText()
	c.ShowReview("tab", "main.go", text(c), "new\n")
	if !c.doc.Dirty() {
		t.Fatal("the original edit should remain dirty before review")
	}
	if _, err := c.AcceptReview(version, "new\n"); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, path); got != "new\n" {
		t.Fatalf("saved file %q", got)
	}
	if c.doc.Dirty() || text(c) != "new\n" {
		t.Fatalf("accepted buffer %q dirty=%v", text(c), c.doc.Dirty())
	}
	if _, active := c.ActiveReview(); active {
		t.Fatal("accepted review is still visible")
	}
	keys(c, "u")
	if text(c) != "old!\n" {
		t.Fatalf("one undo should restore the dirty pre-review text, got %q", text(c))
	}
}

func TestReviewRejectsStaleAccept(t *testing.T) {
	c, path := newCore(t, "abc\n")
	_, version := c.BufferText()
	c.ShowReview("tab", "main.go", "abc\n", "proposal\n")
	keys(c, "x")
	if _, err := c.AcceptReview(version, "proposal\n"); err == nil || !strings.Contains(err.Error(), "changed") {
		t.Fatalf("stale accept: %v", err)
	}
	if got := text(c); got != "bc\n" {
		t.Fatalf("stale accept changed buffer to %q", got)
	}
	if got := readFile(t, path); got != "abc\n" {
		t.Fatalf("stale accept wrote %q", got)
	}
	if id, active := c.ActiveReview(); !active || id != "tab" {
		t.Fatal("stale review should stay open")
	}
}

func TestReviewKeys(t *testing.T) {
	c, _ := newCore(t, "a\n")
	c.ShowReview("tab", "main.go", "a\n", "b\n")
	if got := c.ReviewKey("y"); got != ReviewAccept {
		t.Fatalf("y = %v", got)
	}
	if got := c.ReviewKey("n"); got != ReviewReject {
		t.Fatalf("n = %v", got)
	}
	if got := c.ReviewKey("н"); got != ReviewAccept {
		t.Fatalf("н (the Y key) = %v", got)
	}
	if got := c.ReviewKey("т"); got != ReviewReject {
		t.Fatalf("т (the N key) = %v", got)
	}
	c.ReviewKey("<C-q>")
	if got := c.ReviewKey("в"); got != ReviewNone || !c.Detach() {
		t.Fatalf("detach: decision=%v detach=%v", got, c.Detach())
	}
}

func TestReviewRendersInlineBesidePanel(t *testing.T) {
	c, _ := newCore(t, "a\n")
	c.ShowTerminal("agent-1", "kimi", markedTerminalFrame('A'))
	c.ShowReview("tab", "main.go", "a\n", "b\n")
	var g ui.Grid
	c.Render(&g)

	// The diff draws inside the editor area, not over the whole screen.
	diffY := c.tabRows()
	if diffY != 0 {
		if got := g.At(0, 0).Ch; got != ' ' {
			t.Fatalf("review tab not inline in the editor area: %q", got)
		}
	}
	if got := g.At(0, diffY).Ch; got != '@' {
		t.Fatalf("review diff not inline below its tab: %q", got)
	}
	if !strings.Contains(gridText(&g), reviewAcceptLabel) || !strings.Contains(gridText(&g), reviewDeclineLabel) {
		t.Fatalf("review actions are not visible:\n%s", gridText(&g))
	}
	// The agent panel stays visible beside the editor.
	if got := g.At(20, 0).Ch; got != 'A' {
		t.Fatalf("agent panel hidden by the review: %q", got)
	}
}

func TestPanelRenderDoesNotAllocate(t *testing.T) {
	c, _ := newCore(t, "a\n")
	frame := term.Frame{Width: 40, Height: 9, Cells: make([]ui.Cell, 40*9)}
	c.ShowTerminal("a1", "shell", frame)
	var g ui.Grid
	c.Render(&g)
	if n := testing.AllocsPerRun(50, func() { c.Render(&g) }); n != 0 {
		t.Errorf("terminal: %v allocations per frame", n)
	}
	c.TerminalExited("a1", 0)
	c.Render(&g)
	if n := testing.AllocsPerRun(50, func() { c.Render(&g) }); n != 0 {
		t.Errorf("editor after an agent: %v allocations per frame", n)
	}

	c.HideTerminal()
	c.ShowReview("tab", "main.go", "a\n", "b\n")
	c.SetReviewError(&reviewStaleError{})
	c.Render(&g)
	if n := testing.AllocsPerRun(50, func() { c.Render(&g) }); n != 0 {
		t.Errorf("review: %v allocations per frame", n)
	}
}

func TestBlockingReviewWrapsOptionsToTwoLines(t *testing.T) {
	c, _ := newCore(t, "a\n")
	c.Resize(48, 12)
	c.ShowReview("tab", "main.go", "a\n", "b\n")
	if got := c.reviewFooterRows(48, 12); got != 2 {
		t.Fatalf("footer rows at width 48 = %d, want 2", got)
	}
	var g ui.Grid
	c.Render(&g)
	row1 := gridRow(&g, g.H-3)
	row2 := gridRow(&g, g.H-2)
	if !strings.Contains(row1, "REVIEW main.go") || !strings.Contains(row1, "y accept") || !strings.Contains(row1, "n reject") {
		t.Fatalf("row1 missing header/options: %q", row1)
	}
	if !strings.Contains(row2, "Ctrl-q d detach") || !strings.Contains(row2, reviewAcceptLabel) || !strings.Contains(row2, reviewDeclineLabel) {
		t.Fatalf("row2 missing wrapped option or buttons: %q", row2)
	}
	if n := testing.AllocsPerRun(50, func() { c.Render(&g) }); n != 0 {
		t.Errorf("2-line blocking review allocated %v times per frame", n)
	}
}

func gridRow(g *ui.Grid, y int) string {
	var b strings.Builder
	for x := 0; x < g.W; x++ {
		if ch := g.At(x, y).Ch; ch != 0 {
			b.WriteRune(ch)
		}
	}
	return b.String()
}
