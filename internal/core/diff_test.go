package core

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DmitriiTrifonov/ezh/internal/ui"
	"github.com/DmitriiTrifonov/ezh/internal/vim"
)

// reviewKeys feeds keys to the open review (diff) view the same way the
// server does: core.Key does not route review keys, the session does.
func reviewKeys(c *Core, s string) {
	for _, k := range vim.Keys(s) {
		c.ReviewKey(k)
	}
}

// sampleDiff is a git-style unified diff with two hunks, used across these
// tests to exercise the general diff view without running git.
var sampleDiff = []string{
	"--- a",
	"+++ b",
	"@@ -1,3 +1,3 @@",
	" one",
	"-two",
	"+TWO",
	" three",
	"@@ -5,2 +5,3 @@",
	" five",
	"+six",
	" seven",
}

func TestUnifiedDiffLinesModel(t *testing.T) {
	got := UnifiedDiffLines("a", "b", "one\ntwo\nthree\n", "one\nTWO\nthree\n")
	// The shared lineDiff emits the added side before the deleted side for a
	// substitution; the side-by-side view pairs them regardless of order.
	want := []string{
		"--- a",
		"+++ b",
		"@@ -1,3 +1,3 @@",
		" one",
		"+TWO",
		"-two",
		" three",
	}
	if len(got) != len(want) {
		t.Fatalf("UnifiedDiffLines = %#v, want %#v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("line %d = %q, want %q", i, got[i], want[i])
		}
	}
}

func TestUnifiedDiffLinesMultipleHunks(t *testing.T) {
	old := "one\n2\n3\n4\n5\n6\n7\n8\nfive\n"
	new := "ONE\n2\n3\n4\n5\n6\n7\n8\nFIVE\n"
	got := UnifiedDiffLines("a", "b", old, new)
	hunks := 0
	for _, l := range got {
		if strings.HasPrefix(l, "@@") {
			hunks++
		}
	}
	if hunks != 2 {
		t.Fatalf("expected 2 hunks, got %d in %#v", hunks, got)
	}
}

func TestSetDiffViewParsesHunks(t *testing.T) {
	c, _ := newCore(t, "x\n")
	c.SetDiffView("a → b", sampleDiff)
	if c.review.kind != reviewDiff {
		t.Fatalf("review kind = %v, want reviewDiff", c.review.kind)
	}
	if len(c.review.hunks) != 2 {
		t.Fatalf("hunks = %d, want 2", len(c.review.hunks))
	}
	// Unified display keeps the original lines.
	if c.review.hunks[0].dispStart != 2 || c.review.hunks[0].dispEnd != 7 {
		t.Fatalf("hunk0 unified range = [%d,%d), want [2,7)", c.review.hunks[0].dispStart, c.review.hunks[0].dispEnd)
	}
	// Side-by-side rows pair the -two/+TWO change into one row.
	var paired, added, context, header int
	for _, r := range c.review.rows {
		switch r.kind {
		case 'x':
			paired++
			if r.left != "two" || r.right != "TWO" {
				t.Fatalf("paired row = %q/%q", r.left, r.right)
			}
		case '+':
			added++
			if r.right != "six" {
				t.Fatalf("added row = %q", r.right)
			}
		case ' ':
			context++
		case '@':
			header++
		}
	}
	if paired != 1 || added != 1 || header != 2 {
		t.Fatalf("rows: paired=%d added=%d header=%d", paired, added, header)
	}
	if c.review.hunks[0].sideStart != 2 || c.review.hunks[0].sideEnd != 6 {
		t.Fatalf("hunk0 side range = [%d,%d), want [2,6)", c.review.hunks[0].sideStart, c.review.hunks[0].sideEnd)
	}
	if _, ok := c.ActiveReview(); !ok {
		t.Fatal("ActiveReview should report the diff view")
	}
	// The unified view shows the raw diff lines verbatim.
	if len(c.review.lines) != len(sampleDiff) {
		t.Fatalf("unified lines = %d, want %d", len(c.review.lines), len(sampleDiff))
	}
	for i := range sampleDiff {
		if c.review.lines[i] != sampleDiff[i] {
			t.Fatalf("unified line %d = %q, want %q", i, c.review.lines[i], sampleDiff[i])
		}
	}
}

func TestSetDiffViewNoChanges(t *testing.T) {
	c, _ := newCore(t, "x\n")
	c.SetDiffView("a → b", nil)
	if len(c.review.hunks) != 0 {
		t.Fatalf("hunks = %d, want 0", len(c.review.hunks))
	}
	if len(c.review.lines) != 1 || c.review.lines[0] != "(no changes)" {
		t.Fatalf("lines = %#v, want [(no changes)]", c.review.lines)
	}
}

func TestDiffViewHunkNavigation(t *testing.T) {
	c, _ := newCore(t, "x\n")
	c.SetDiffView("a → b", sampleDiff)
	if c.review.selected != 0 {
		t.Fatalf("initial selected = %d, want 0", c.review.selected)
	}
	// ]h moves to the next hunk (two-key sequence navigates once).
	reviewKeys(c, "]h")
	if c.review.selected != 1 {
		t.Fatalf("after ]h selected = %d, want 1", c.review.selected)
	}
	// A plain ] also moves forward.
	reviewKeys(c, "]")
	if c.review.selected != 0 {
		t.Fatalf("after ] wrap selected = %d, want 0", c.review.selected)
	}
	// [h moves backward with wrap.
	reviewKeys(c, "[h")
	if c.review.selected != 1 {
		t.Fatalf("after [h selected = %d, want 1", c.review.selected)
	}
	// The trailing key of a ]x sequence only clears the prefix: ] already
	// moved to hunk 0, and j (scroll) must not move the hunk selection.
	reviewKeys(c, "]j")
	if c.review.selected != 0 {
		t.Fatalf("after ]j selected = %d, want 0", c.review.selected)
	}
}

func TestDiffViewToggleSideBySide(t *testing.T) {
	c, _ := newCore(t, "x\n")
	c.SetDiffView("a → b", sampleDiff)
	if c.review.side {
		t.Fatal("diff view should start unified")
	}
	reviewKeys(c, "<Tab>")
	if !c.review.side {
		t.Fatal("Tab should switch to side-by-side")
	}
	reviewKeys(c, "v")
	if c.review.side {
		t.Fatal("v should switch back to unified")
	}
}

func TestDiffViewClose(t *testing.T) {
	c, _ := newCore(t, "x\n")
	c.SetDiffView("a → b", sampleDiff)
	reviewKeys(c, "q")
	if c.review.kind != reviewNone {
		t.Fatalf("q should close the diff view, kind = %v", c.review.kind)
	}
	c.SetDiffView("a → b", sampleDiff)
	reviewKeys(c, "<Esc>")
	if c.review.kind != reviewNone {
		t.Fatalf("Esc should close the diff view, kind = %v", c.review.kind)
	}
}

func TestDiffViewDoesNotChangeBuffer(t *testing.T) {
	c, path := newCore(t, "one\ntwo\n")
	before := text(c)
	c.SetDiffView("a → b", sampleDiff)
	reviewKeys(c, "]h")
	reviewKeys(c, "v")
	reviewKeys(c, "q")
	if text(c) != before {
		t.Fatalf("buffer changed: %q → %q", before, text(c))
	}
	if readFile(t, path) != "one\ntwo\n" {
		t.Fatal("file on disk changed")
	}
}

func TestDiffViewRenderDoesNotAllocate(t *testing.T) {
	c, _ := newCore(t, "x\n")
	c.SetDiffView("a → b", sampleDiff)
	var g ui.Grid
	c.Render(&g) // warm up
	c.Render(&g)
	if n := testing.AllocsPerRun(50, func() { c.Render(&g) }); n != 0 {
		t.Errorf("unified diff render: %v allocations per frame", n)
	}
	c.review.side = true
	c.Render(&g)
	if n := testing.AllocsPerRun(50, func() { c.Render(&g) }); n != 0 {
		t.Errorf("side-by-side diff render: %v allocations per frame", n)
	}
}

func TestDiffCommandTwoFiles(t *testing.T) {
	c, path := newCore(t, "one\n")
	dir := filepath.Dir(path)
	other := filepath.Join(dir, "other.txt")
	if err := os.WriteFile(other, []byte("two\n"), 0o640); err != nil {
		t.Fatal(err)
	}
	for {
		if _, ok := c.TakeGitRequest(); !ok {
			break
		}
	}
	c.exec("diff " + path + " " + other)
	req, ok := c.TakeGitRequest()
	if !ok {
		t.Fatal(":diff <fileA> <fileB> recorded no git request")
	}
	if req.Kind != GitDiffFiles {
		t.Fatalf("kind = %v, want GitDiffFiles", req.Kind)
	}
	if len(req.Paths) != 2 || req.Paths[0] != path || req.Paths[1] != other {
		t.Fatalf("paths = %#v", req.Paths)
	}
}

func TestDiffCommandRefsAndDefaults(t *testing.T) {
	c, _ := newCore(t, "one\n")
	// Without a git repository, :diff with no args is a usage error.
	for {
		if _, ok := c.TakeGitRequest(); !ok {
			break
		}
	}
	c.exec("diff")
	if _, ok := c.TakeGitRequest(); ok {
		t.Fatal(":diff outside a repository should not queue a git request")
	}
	if msg, err := c.Message(); !err || !strings.Contains(msg, "usage") {
		t.Fatalf("message = %q err=%v, want a usage error", msg, err)
	}
	// Inside a repository, no args means worktree vs HEAD.
	c.SetGitRepo(filepath.Dir(c.doc.Path))
	for {
		if _, ok := c.TakeGitRequest(); !ok {
			break
		}
	}
	c.exec("diff")
	req, ok := c.TakeGitRequest()
	if !ok || req.Kind != GitDiffRefs || req.RefA != "HEAD" || req.RefB != "" {
		t.Fatalf(":diff = %+v ok=%v, want GitDiffRefs HEAD→worktree", req, ok)
	}
	// Two refs.
	c.exec("diff main feature")
	req, ok = c.TakeGitRequest()
	if !ok || req.Kind != GitDiffRefs || req.RefA != "main" || req.RefB != "feature" {
		t.Fatalf(":diff main feature = %+v ok=%v", req, ok)
	}
	// One ref compares against the worktree.
	c.exec("diff v1.0")
	req, ok = c.TakeGitRequest()
	if !ok || req.Kind != GitDiffRefs || req.RefA != "v1.0" || req.RefB != "" {
		t.Fatalf(":diff v1.0 = %+v ok=%v", req, ok)
	}
}

func TestDiffCommandNonFilesFallBackToRefs(t *testing.T) {
	c, _ := newCore(t, "one\n")
	c.SetGitRepo(filepath.Dir(c.doc.Path))
	for {
		if _, ok := c.TakeGitRequest(); !ok {
			break
		}
	}
	// Neither argument is an existing file, so they are treated as refs.
	c.exec("diff main..feature HEAD")
	req, ok := c.TakeGitRequest()
	if !ok || req.Kind != GitDiffRefs || req.RefA != "main..feature" || req.RefB != "HEAD" {
		t.Fatalf("non-file args = %+v ok=%v, want GitDiffRefs", req, ok)
	}
}

func TestDiffThisComparesBufferWithDisk(t *testing.T) {
	c, path := newCore(t, "one\ntwo\n")
	// Make the buffer dirty so it differs from disk, then compare.
	keys(c, "Gowork\n<Esc>") // append a line → buffer now has unsaved changes
	if !c.doc.Dirty() {
		t.Fatal("buffer should be dirty before :diffthis")
	}
	diskBefore := readFile(t, path)
	bufferText := text(c)
	for {
		if _, ok := c.TakeGitRequest(); !ok {
			break
		}
	}
	c.exec("diffthis")
	req, ok := c.TakeGitRequest()
	if !ok || req.Kind != GitDiffBuffer {
		t.Fatalf(":diffthis = %+v ok=%v, want GitDiffBuffer", req, ok)
	}
	if req.Path != path {
		t.Fatalf("path = %q, want %q", req.Path, path)
	}
	if req.OldText != bufferText {
		t.Fatalf("OldText = %q, want the live buffer %q", req.OldText, bufferText)
	}
	// The comparison must not touch the buffer or the file on disk.
	if text(c) != bufferText || !c.doc.Dirty() {
		t.Fatal(":diffthis changed the buffer or dropped its unsaved state")
	}
	if readFile(t, path) != diskBefore {
		t.Fatal(":diffthis changed the file on disk")
	}
}

func TestDiffThisRequiresAFile(t *testing.T) {
	c, _ := newCore(t, "one\n")
	c.doc.Path = ""
	c.doc.Name = "[scratch]"
	for {
		if _, ok := c.TakeGitRequest(); !ok {
			break
		}
	}
	c.exec("diffthis")
	if _, ok := c.TakeGitRequest(); ok {
		t.Fatal(":diffthis on a nameless buffer should not queue a request")
	}
	if msg, err := c.Message(); !err || !strings.Contains(msg, "no file") {
		t.Fatalf("message = %q err=%v, want a no-file error", msg, err)
	}
}

func TestDiffViewKeyboardYieldsNoDecision(t *testing.T) {
	c, _ := newCore(t, "x\n")
	c.SetDiffView("a → b", sampleDiff)
	// The general diff view never accepts or rejects; every key returns None.
	for _, k := range []string{"]", "[", "v", "j", "k", "y", "n", "q"} {
		if d := c.ReviewKey(k); d != ReviewNone {
			t.Fatalf("key %q returned decision %v, want ReviewNone", k, d)
		}
	}
}

func TestBuildDiffViewSkipsNoNewlineAndMultiFileMeta(t *testing.T) {
	var c Core
	lines := []string{
		"diff --git a/one.txt b/one.txt",
		"--- a/one.txt",
		"+++ b/one.txt",
		"@@ -1 +1 @@",
		"-old",
		`\ No newline at end of file`,
		"+new",
		"diff --git a/two.txt b/two.txt",
		"index 1111111..2222222 100644",
		"--- a/two.txt",
		"+++ b/two.txt",
		"@@ -1 +1 @@",
		"-a",
		"+b",
	}
	c.buildDiffView(lines)
	for _, row := range c.review.rows {
		if row.kind == '+' || row.kind == 'x' {
			if row.right == "No newline at end of file" ||
				strings.HasPrefix(row.right, "diff --git") ||
				strings.HasPrefix(row.right, "index ") ||
				strings.HasPrefix(row.right, "--- ") ||
				strings.HasPrefix(row.right, "+++ ") {
				t.Fatalf("meta/no-newline line misclassified as %q: %+v", row.kind, row)
			}
		}
	}
}

func TestFormatUnifiedMergesCloseHunks(t *testing.T) {
	a := "1\n2\n3\n4\n5\n6\n7\n8\n9\n"
	b := "1\nTWO\n3\n4\n5\nSIX\n7\n8\n9\n"
	lines := UnifiedDiffLines("a.txt", "b.txt", a, b)
	hunkHeaders := 0
	for _, ln := range lines {
		if strings.HasPrefix(ln, "@@") {
			hunkHeaders++
		}
	}
	if hunkHeaders != 1 {
		t.Fatalf("expected 1 merged hunk, got %d:\n%s", hunkHeaders, strings.Join(lines, "\n"))
	}
}

func TestDiffViewHunkChordConsumesH(t *testing.T) {
	var c Core
	a := "1\n2\n3\n4\n5\n6\n7\n8\n9\n10\n11\n12\n13\n"
	b := "ONE\n2\n3\n4\n5\n6\n7\n8\n9\n10\n11\n12\nTHIRTEEN\n"
	c.SetDiffView("a → b", UnifiedDiffLines("a.txt", "b.txt", a, b))
	if len(c.review.hunks) < 2 {
		t.Fatalf("expected >= 2 hunks, got %d", len(c.review.hunks))
	}
	c.diffViewKey("]")
	c.diffViewKey("h")
	if c.review.selected != 1 {
		t.Fatalf("expected hunk 1 after ]h, got %d", c.review.selected)
	}
	if c.review.hunkPrefix != 0 {
		t.Fatalf("expected hunkPrefix cleared after ]h")
	}
}
