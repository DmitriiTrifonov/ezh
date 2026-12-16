package core

import (
	"strings"
	"testing"

	"github.com/DmitriiTrifonov/ezh/internal/buffer"
	"github.com/DmitriiTrifonov/ezh/internal/ui"
)

// agentEdit applies text on behalf of an agent and records a proposed
// changeset, the way the server does for a propose-mode MCP agent.
func agentEdit(t *testing.T, c *Core, path, agent, text string) {
	t.Helper()
	base, version := c.BufferText()
	if _, err := c.EditAt(version, 0, len(base), text, buffer.Author(3)); err != nil {
		t.Fatal(err)
	}
	info := c.BufferInfo()
	c.NoteAgentEdit(agent, path, base, version, info.Version)
}

func TestChangesetAcceptHunks(t *testing.T) {
	c, path := newCore(t, "a\nb\nc\n")
	agentEdit(t, c, path, "kimi", "a\nB\nc\nd\n")
	if !c.ChangesetPending("kimi") {
		t.Fatal("changeset was not recorded")
	}
	if _, err := c.OpenChangeset("kimi"); err != nil {
		t.Fatal(err)
	}
	if id, active := c.ActiveReview(); !active || id != "changeset:kimi" {
		t.Fatalf("review id %q active=%v", id, active)
	}
	if got := len(c.review.hunks); got != 2 {
		t.Fatalf("hunks = %d, want 2", got)
	}
	c.ReviewKey("y")
	if !c.ChangesetPending("kimi") {
		t.Fatal("changeset resolved before the second hunk was accepted")
	}
	if got := text(c); got != "a\nB\nc\nd\n" {
		t.Fatalf("accept changed the buffer: %q", got)
	}
	c.ReviewKey("y")
	if _, ok := c.ActiveReview(); ok {
		t.Fatal("review is still open after accepting every hunk")
	}
	if c.ChangesetPending("kimi") {
		t.Fatal("changeset is still pending")
	}
	if agentName, resolvedPath, ok := c.TakeChangesetResolved(); !ok || agentName != "kimi" || resolvedPath != path {
		t.Fatalf("resolved = %q %q %v", agentName, resolvedPath, ok)
	}
}

func TestChangesetRejectHunk(t *testing.T) {
	c, path := newCore(t, "a\nb\nc\n")
	agentEdit(t, c, path, "kimi", "a\nB\nc\nD\n")
	if _, err := c.OpenChangeset("kimi"); err != nil {
		t.Fatal(err)
	}
	c.ReviewKey("n")
	if got := text(c); got != "a\nb\nc\nD\n" {
		t.Fatalf("one reject should restore only the selected hunk, got %q", got)
	}
	if !c.ChangesetPending("kimi") {
		t.Fatal("changeset resolved after one of two hunks")
	}
	c.ReviewKey("n")
	if got := text(c); got != "a\nb\nc\n" {
		t.Fatalf("reverting all hunks: %q", got)
	}
	if _, ok := c.ActiveReview(); ok {
		t.Fatal("review is still open after reverting every hunk")
	}
}

func TestChangesetRejectAllAndClose(t *testing.T) {
	c, path := newCore(t, "a\nb\n")
	agentEdit(t, c, path, "mcp", "x\ny\n")
	if _, err := c.OpenChangeset(""); err != nil {
		t.Fatal(err)
	}
	c.ReviewKey("N")
	if got := text(c); got != "a\nb\n" {
		t.Fatalf("revert all: %q", got)
	}
	if c.ChangesetPending("mcp") {
		t.Fatal("changeset survived revert all")
	}

	agentEdit(t, c, path, "mcp", "a\nB\n")
	if _, err := c.OpenChangeset("mcp"); err != nil {
		t.Fatal(err)
	}
	c.ReviewKey("q")
	if got := text(c); got != "a\nB\n" {
		t.Fatalf("closing without a decision changed the buffer: %q", got)
	}
	if !c.ChangesetPending("mcp") {
		t.Fatal("closing the review discarded the changeset")
	}
}

func TestAgentGutterMarks(t *testing.T) {
	c, path := newCore(t, "a\nb\nc\n")
	agentEdit(t, c, path, "kimi", "a\nB\nc\nd\n")

	current, _ := c.BufferText()
	marks := buildAgentMarks("a\nb\nc\n", current)
	if len(marks) != 4 {
		t.Fatalf("marks = %d lines, want 4", len(marks))
	}
	if marks[1] != agentMarkModified || marks[3] != agentMarkAdded {
		t.Fatalf("marks = %v, want line 1 modified and line 3 added", marks)
	}

	var g ui.Grid
	c.Render(&g)
	if got := g.At(3, 1).Ch; got != '~' {
		t.Fatalf("line 2 gutter = %q, want ~", got)
	}
	if got := g.At(3, 3).Ch; got != '+' {
		t.Fatalf("line 4 gutter = %q, want +", got)
	}
}

func TestChangesetListPalette(t *testing.T) {
	// Several files across agents: :agent review lists them.
	c, path := newCore(t, "a\n")
	agentEdit(t, c, path, "kimi", "b\n")
	c.NoteAgentEdit("kimi", "/elsewhere/other.go", "x\n", 0, 1)
	c.NoteAgentEdit("mcp", "/tmp/third.go", "y\n", 0, 1)
	if err := c.openChangesetList(""); err != nil {
		t.Fatal(err)
	}
	if c.palette.kind != paletteAgentChanges {
		t.Fatalf("palette kind = %d, want agent changes", c.palette.kind)
	}
	if len(c.palette.all) != 3 {
		t.Fatalf("palette has %d entries, want 3", len(c.palette.all))
	}

	// A single file opens directly.
	c2, path2 := newCore(t, "a\n")
	agentEdit(t, c2, path2, "kimi", "b\n")
	if err := c2.openChangesetList(""); err != nil {
		t.Fatal(err)
	}
	if _, active := c2.ActiveReview(); !active {
		t.Fatal("a single-file changeset did not open directly")
	}
}

func TestChangesetMouseAcceptAndDecline(t *testing.T) {
	c, path := newCore(t, "a\nb\n")
	c.Resize(80, 20)
	agentEdit(t, c, path, "kimi", "a\nB\n")
	if _, err := c.OpenChangeset("kimi"); err != nil {
		t.Fatal(err)
	}
	x, y, w, h := c.editorArea()
	_, declineX := reviewButtonPositions(w)
	c.ReviewMouse(Mouse{X: x + declineX + 1, Y: y + h - 2, Action: Press})
	if _, active := c.ActiveReview(); active {
		t.Fatal("decline left the review open")
	}
	if got := readFile(t, path); got != "a\nb\n" {
		t.Fatalf("decline did not save the baseline: %q", got)
	}

	agentEdit(t, c, path, "kimi", "a\nB\n")
	if _, err := c.OpenChangeset("kimi"); err != nil {
		t.Fatal(err)
	}
	acceptX, _ := reviewButtonPositions(w)
	c.ReviewMouse(Mouse{X: x + acceptX + 1, Y: y + h - 2, Action: Press})
	if _, active := c.ActiveReview(); active {
		t.Fatal("accept left the review open")
	}
	if got := text(c); got != "a\nB\n" {
		t.Fatalf("accept changed the proposed text: %q", got)
	}
}

func TestChangesetRejectStale(t *testing.T) {
	c, path := newCore(t, "a\n")
	agentEdit(t, c, path, "kimi", "b\n")
	if _, err := c.OpenChangeset("kimi"); err != nil {
		t.Fatal(err)
	}
	if _, err := c.EditAt(c.versionOf(path), 0, 1, "Z", AuthorUser); err != nil {
		t.Fatal(err)
	}
	c.ReviewKey("n")
	if !strings.Contains(c.review.status, "changed while the review was open") {
		t.Fatalf("stale reject status: %q", c.review.status)
	}
	if got := text(c); got != "Z\n" {
		t.Fatalf("stale reject changed the buffer to %q", got)
	}
}

func TestAcceptAgentChangesOnlyResolvesSelectedAgent(t *testing.T) {
	c, path := newCore(t, "before\n")
	before, text, err := c.BufferTextPath("")
	if err != nil {
		t.Fatal(err)
	}
	after, err := c.EditAtPath("", before.Version, 0, 0, "agent ", AuthorAgent)
	if err != nil {
		t.Fatal(err)
	}
	c.NoteAgentEdit("auto-agent", path, text, before.Version, after.Version)
	c.NoteAgentEdit("other-agent", path, text, before.Version, after.Version)
	if _, err := c.OpenChangeset("auto-agent"); err != nil {
		t.Fatal(err)
	}
	if got := c.AcceptAgentChanges("auto-agent"); got != 1 {
		t.Fatalf("accepted = %d, want 1", got)
	}
	if c.ChangesetPending("auto-agent") || !c.ChangesetPending("other-agent") {
		t.Fatalf("pending auto=%v other=%v", c.ChangesetPending("auto-agent"), c.ChangesetPending("other-agent"))
	}
	if _, active := c.ActiveReview(); active {
		t.Fatal("accepted agent review is still active")
	}
	if _, got, _ := c.BufferTextPath(""); got != "agent before\n" {
		t.Fatalf("accepting changes altered the text: %q", got)
	}
}

func TestChangesetSessionAutoKeyAndMouse(t *testing.T) {
	c, path := newCore(t, "a\nb\n")
	c.Resize(80, 16)

	// Non-PTY changeset: no auto option, 'a' does nothing.
	agentEdit(t, c, path, "mcp", "a\nB\n")
	if _, err := c.OpenChangeset("mcp"); err != nil {
		t.Fatal(err)
	}
	var g ui.Grid
	c.Render(&g)
	if got := gridText(&g); strings.Contains(got, reviewAutoLabel) || strings.Contains(got, "a auto") {
		t.Fatalf("non-PTY changeset unexpectedly shows auto option:\n%s", got)
	}
	c.ReviewKey("a")
	if _, active := c.ActiveReview(); !active {
		t.Fatal("non-PTY review closed on 'a'")
	}
	if id, ok := c.TakeReviewAutoAgent(); ok || id != "" {
		t.Fatalf("unexpected auto agent %q ok=%v", id, ok)
	}
	c.ReviewKey("q")

	// PTY changeset: shows auto option, 'a' accepts and requests session auto.
	c.MarkAgentSessionAuto("pty-1", path) // no-op before edit exists
	agentEdit(t, c, path, "pty-1", "a\nC\n")
	c.MarkAgentSessionAuto("pty-1", path)
	if _, err := c.OpenChangeset("pty-1"); err != nil {
		t.Fatal(err)
	}
	c.Render(&g)
	if got := gridText(&g); !strings.Contains(got, reviewAutoLabel) || !strings.Contains(got, "a auto") {
		t.Fatalf("PTY changeset missing auto option:\n%s", got)
	}
	c.ReviewKey("ф") // Russian layout for 'a'
	if _, active := c.ActiveReview(); active {
		t.Fatal("PTY review stayed open after pressing auto key")
	}
	if c.ChangesetPending("pty-1") {
		t.Fatal("PTY changeset still pending after auto key")
	}
	if !c.ChangesetPending("mcp") {
		t.Fatal("other agent changeset was cleared by PTY auto")
	}
	if id, ok := c.TakeReviewAutoAgent(); !ok || id != "pty-1" {
		t.Fatalf("TakeReviewAutoAgent() = %q, %v; want pty-1, true", id, ok)
	}

	// Clicking [Auto session] triggers the same session auto-accept.
	agentEdit(t, c, path, "pty-1", "a\nD\n")
	c.MarkAgentSessionAuto("pty-1", path)
	if _, err := c.OpenChangeset("pty-1"); err != nil {
		t.Fatal(err)
	}
	x, y, w, h := c.editorArea()
	btns := layoutReviewButtons(w, true)
	c.ReviewMouse(Mouse{X: x + btns.auto.x + 1, Y: y + h - 2, Action: Press})
	if _, active := c.ActiveReview(); active {
		t.Fatal("PTY review stayed open after clicking [Auto session]")
	}
	if id, ok := c.TakeReviewAutoAgent(); !ok || id != "pty-1" {
		t.Fatalf("mouse TakeReviewAutoAgent() = %q, %v; want pty-1, true", id, ok)
	}

	// Closing the PTY clears the auto option from an open review.
	agentEdit(t, c, path, "pty-1", "a\nE\n")
	c.MarkAgentSessionAuto("pty-1", path)
	if _, err := c.OpenChangeset("pty-1"); err != nil {
		t.Fatal(err)
	}
	c.CloseTerminal("pty-1")
	c.Render(&g)
	if got := gridText(&g); strings.Contains(got, reviewAutoLabel) || strings.Contains(got, "a auto") {
		t.Fatalf("exited PTY review still shows auto option:\n%s", got)
	}
}

func TestChangesetReviewTwoLineFooterAndZeroAllocs(t *testing.T) {
	c, path := newCore(t, "a\nb\n")
	agentEdit(t, c, path, "pty-1", "a\nB\n")
	c.MarkAgentSessionAuto("pty-1", path)
	if _, err := c.OpenChangeset("pty-1"); err != nil {
		t.Fatal(err)
	}

	// Wide screen fits on one line.
	c.Resize(180, 16)
	if got := c.reviewFooterRows(180, 16); got != 1 {
		t.Fatalf("wide footer rows = %d, want 1", got)
	}
	var g ui.Grid
	c.Render(&g)
	wideRow := gridRow(&g, g.H-2)
	for _, want := range []string{"REVIEW", "y accept", "a auto", "q close", reviewAcceptLabel, reviewAutoLabel, reviewDeclineLabel} {
		if !strings.Contains(wideRow, want) {
			t.Fatalf("wide single-line footer missing %q: %q", want, wideRow)
		}
	}
	if n := testing.AllocsPerRun(50, func() { c.Render(&g) }); n != 0 {
		t.Errorf("1-line changeset review allocated %v times per frame", n)
	}

	// 80-column screen wraps cleanly to two lines with all options and buttons visible.
	c.Resize(80, 16)
	if got := c.reviewFooterRows(80, 16); got != 2 {
		t.Fatalf("80-col footer rows = %d, want 2", got)
	}
	c.Render(&g)
	row1 := gridRow(&g, g.H-3)
	row2 := gridRow(&g, g.H-2)
	for _, want := range []string{"REVIEW", "hunk 1/1", "y accept", "n revert", "a auto"} {
		if !strings.Contains(row1, want) {
			t.Fatalf("row1 missing %q: %q", want, row1)
		}
	}
	for _, want := range []string{"N decline+save", "Ctrl-s save", "q close", reviewAcceptLabel, reviewAutoLabel, reviewDeclineLabel} {
		if !strings.Contains(row2, want) {
			t.Fatalf("row2 missing %q: %q", want, row2)
		}
	}
	if n := testing.AllocsPerRun(50, func() { c.Render(&g) }); n != 0 {
		t.Errorf("2-line changeset review allocated %v times per frame", n)
	}

	// Very narrow pane compacts [Auto session] to [Auto] without overlap.
	c.Resize(30, 16)
	c.Render(&g)
	narrowRow2 := gridRow(&g, g.H-2)
	for _, want := range []string{reviewAcceptLabel, reviewAutoShortLabel, reviewDeclineLabel} {
		if !strings.Contains(narrowRow2, want) {
			t.Fatalf("narrow row2 missing %q: %q", want, narrowRow2)
		}
	}
}
