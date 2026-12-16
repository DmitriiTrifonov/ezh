package core

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/DmitriiTrifonov/ezh/internal/edit"
	"github.com/DmitriiTrifonov/ezh/internal/git"
	"github.com/DmitriiTrifonov/ezh/internal/ui"
)

func setTestGit(t *testing.T, c *Core, status git.Status, head, work []git.Hunk) {
	t.Helper()
	c.SetGitRepo(filepath.Dir(c.doc.Path))
	for {
		if _, ok := c.TakeGitRequest(); !ok {
			break
		}
	}
	c.SetGitStatus(status)
	c.SetGitDiff(c.doc.Path, head, work)
}

func TestGitGutterMarksAndStatus(t *testing.T) {
	c, _ := newCore(t, "one\ntwo\nthree\nfour\nfive\nsix\n")
	setTestGit(t, c, git.Status{
		Branch: "main",
		Files:  []git.FileStatus{{Path: filepath.Base(c.doc.Path), Index: '.', Worktree: 'M', Unstaged: true}},
	}, []git.Hunk{
		{Path: filepath.Base(c.doc.Path), OldStart: 1, OldLines: 3, NewStart: 1, NewLines: 3, Lines: []git.Line{
			{Kind: ' ', Text: "one"}, {Kind: '-', Text: "two"}, {Kind: '+', Text: "TWO"}, {Kind: ' ', Text: "three"},
		}},
		{Path: filepath.Base(c.doc.Path), OldStart: 5, OldLines: 2, NewStart: 5, NewLines: 2, Lines: []git.Line{
			{Kind: ' ', Text: "five"}, {Kind: '+', Text: "six"},
		}},
	}, nil)

	if gw := c.gutterWidth(c.text()); gw != 5 {
		t.Fatalf("gutter width = %d, want 5 (numbers + git sign)", gw)
	}
	if c.gitStatusText() == "" {
		t.Fatalf("git summary is empty, branch=%q status=%+v", c.git.branch, c.git.status)
	}
	var g ui.Grid
	c.Render(&g)
	if got := g.At(3, 1).Ch; got != '~' {
		t.Fatalf("changed-line mark = %q, want ~", got)
	}
	if got := g.At(3, 5).Ch; got != '+' {
		t.Fatalf("added-line mark = %q, want +", got)
	}
	lines, _ := rows(c)
	if !strings.Contains(lines[len(lines)-2], "main ●1") {
		t.Fatalf("status bar has no branch summary: %q", lines[len(lines)-2])
	}
}

func TestGitRenderDoesNotAllocate(t *testing.T) {
	c, _ := newCore(t, "one\ntwo\nthree\n")
	path := filepath.Base(c.doc.Path)
	setTestGit(t, c, git.Status{Branch: "main", Files: []git.FileStatus{{Path: path, Index: '.', Worktree: 'M', Unstaged: true}}},
		[]git.Hunk{{Path: path, OldStart: 1, OldLines: 3, NewStart: 1, NewLines: 3, Lines: []git.Line{
			{Kind: ' ', Text: "one"}, {Kind: '-', Text: "two"}, {Kind: '+', Text: "TWO"}, {Kind: ' ', Text: "three"},
		}}}, nil)
	c.Key("j")
	if req, ok := c.TakeGitRequest(); ok {
		c.SetGitBlame(c.doc.Path, req.Line, git.Blame{Commit: "abc", Author: "Test", Summary: "fix", Time: time.Now()})
	}
	var g ui.Grid
	c.Render(&g)
	if n := testing.AllocsPerRun(50, func() { c.Render(&g) }); n != 0 {
		t.Fatalf("git gutter/blame Render allocated %.2f times per frame", n)
	}
}

func TestGitHunkNavigationAndStageRequest(t *testing.T) {
	c, _ := newCore(t, "one\ntwo\nthree\nfour\nfive\nsix\nseven\n")
	path := filepath.Base(c.doc.Path)
	head := []git.Hunk{
		{Path: path, OldStart: 2, OldLines: 3, NewStart: 2, NewLines: 3, Lines: []git.Line{
			{Kind: ' ', Text: "two"}, {Kind: '-', Text: "three"}, {Kind: '+', Text: "THREE"}, {Kind: ' ', Text: "four"},
		}},
		{Path: path, OldStart: 6, OldLines: 2, NewStart: 6, NewLines: 2, Lines: []git.Line{
			{Kind: ' ', Text: "six"}, {Kind: '-', Text: "seven"}, {Kind: '+', Text: "SEVEN"},
		}},
	}
	setTestGit(t, c, git.Status{Branch: "main"}, head, head)
	for {
		if _, ok := c.TakeGitRequest(); !ok {
			break
		}
	}

	keys(c, "]c")
	if line := editLine(c); line != 2 {
		t.Fatalf("first ]c landed on line %d, want 2", line+1)
	}
	keys(c, "]c")
	if line := editLine(c); line != 6 {
		t.Fatalf("second ]c landed on line %d, want 6", line+1)
	}
	keys(c, "[c")
	if line := editLine(c); line != 2 {
		t.Fatalf("[c landed on line %d, want 2", line+1)
	}

	c.Key("<Space>")
	c.Key("g")
	c.Key("s")
	req, ok := c.TakeGitRequest()
	if !ok || req.Kind != GitStageHunk || req.Path != c.doc.Path || hunkStart(req.Hunk) != 3 {
		t.Fatalf("stage request = %+v, ok=%v", req, ok)
	}
}

func editLine(c *Core) int { return edit.LineOf(c.text(), c.primary().Head) }

func TestGitStatusPaletteAndBranches(t *testing.T) {
	c, _ := newCore(t, "one\n")
	setTestGit(t, c, git.Status{Branch: "main", Files: []git.FileStatus{
		{Path: "main.go", Index: '.', Worktree: 'M', Unstaged: true},
		{Path: "gone.go", Index: 'D', Worktree: '.', Staged: true},
	}}, nil, nil)
	for {
		if _, ok := c.TakeGitRequest(); !ok {
			break
		}
	}
	keys(c, ":git status<CR>")
	if c.palette.kind != paletteGitStatus || len(c.palette.items) != 2 {
		t.Fatalf("status palette = %+v", c.palette)
	}
	if c.palette.items[0].detail != ".M" {
		t.Fatalf("status detail = %q", c.palette.items[0].detail)
	}
	c.Key("<Esc>")
	keys(c, ":git branch<CR>")
	req, ok := c.TakeGitRequest()
	if !ok || req.Kind != GitBranches {
		t.Fatalf("branch request = %+v, ok=%v", req, ok)
	}
	c.SetGitBranches([]git.Branch{{Name: "main", Current: true}, {Name: "feature"}})
	if c.palette.kind != paletteGitBranches || len(c.palette.items) != 2 {
		t.Fatalf("branch palette = %+v", c.palette)
	}
	if c.palette.items[1].command != "git checkout feature" {
		t.Fatalf("branch command = %q", c.palette.items[1].command)
	}
}

func TestGitBlameRendersAtLineEnd(t *testing.T) {
	c, _ := newCore(t, "one\ntwo\nthree\n")
	setTestGit(t, c, git.Status{Branch: "main"}, nil, nil)
	for {
		if _, ok := c.TakeGitRequest(); !ok {
			break
		}
	}
	c.Key("j")
	req, ok := c.TakeGitRequest()
	if !ok || req.Kind != GitBlame || req.Line != 2 {
		t.Fatalf("blame request = %+v, ok=%v", req, ok)
	}
	c.SetGitBlame(c.doc.Path, req.Line, git.Blame{
		Commit: "abc", Author: "Test", Summary: "fix the thing", Time: time.Now().Add(-48 * time.Hour),
	})
	lines, _ := rows(c)
	if !strings.Contains(strings.Join(lines, "\n"), "Test, 2d ago · fix the thing") {
		t.Fatalf("inline blame missing: %q", lines)
	}
	keys(c, "j")
	if _, ok := c.TakeGitRequest(); !ok {
		t.Fatal("moving the cursor did not request new blame")
	}
}

func TestGitCommitWindow(t *testing.T) {
	c, _ := newCore(t, "one\n")
	setTestGit(t, c, git.Status{
		Branch: "main",
		Files:  []git.FileStatus{{Path: "main.go", Index: '.', Worktree: 'M', Unstaged: true}},
	}, nil, nil)
	for {
		if _, ok := c.TakeGitRequest(); !ok {
			break
		}
	}
	keys(c, ":git commit<CR>")
	if !c.git.commit.active {
		t.Fatal(":git commit did not open the commit window")
	}
	for {
		if _, ok := c.TakeGitRequest(); !ok {
			break
		}
	}
	var g ui.Grid
	c.Resize(60, 16)
	c.Render(&g)
	if !strings.Contains(gridText(&g), "[x]") {
		t.Fatalf("commit window has no file checklist:\n%s", gridText(&g))
	}
	c.Key("<Tab>")
	for _, k := range []string{"f", "i", "x", " ", "i", "t"} {
		c.Key(k)
	}
	c.Key("<C-s>")
	req, ok := c.TakeGitRequest()
	if !ok || req.Kind != GitCommit || req.Message != "fix it" || len(req.Paths) != 1 || req.Paths[0] != "main.go" {
		t.Fatalf("commit request = %+v, ok=%v", req, ok)
	}
	c.CommitSucceeded("0123456789012345678901234567890123456789")
	if c.git.commit.active {
		t.Fatal("commit window stayed open after success")
	}
}

func TestGitCommitWindowValidation(t *testing.T) {
	c, _ := newCore(t, "one\n")
	setTestGit(t, c, git.Status{Branch: "main", Files: []git.FileStatus{{Path: "main.go", Index: '.', Worktree: 'M', Unstaged: true}}}, nil, nil)
	keys(c, ":git commit<CR>")
	c.Key("<C-s>")
	if c.git.commit.err == "" || strings.Contains(c.git.commit.err, "selected") {
		t.Fatalf("empty message error = %q", c.git.commit.err)
	}
	c.Key(" ")
	c.Key("<Tab>")
	c.Key("m")
	c.Key("<C-s>")
	if c.git.commit.err != "select at least one file" {
		t.Fatalf("no-file error = %q", c.git.commit.err)
	}
	c.Key("<Esc>")
	if c.git.commit.active {
		t.Fatal("Esc did not close the commit window")
	}
}

func TestCommitRefreshesRepositoryWithoutNamedDocument(t *testing.T) {
	c, _ := newCore(t, "one\n")
	setTestGit(t, c, git.Status{Branch: "main"}, nil, nil)
	for {
		if _, ok := c.TakeGitRequest(); !ok {
			break
		}
	}
	c.doc.Path = ""
	c.openCommit("")
	req, ok := c.TakeGitRequest()
	if !ok || req.Kind != GitRefresh || req.Path != "" {
		t.Fatalf("commit refresh = %+v, ok=%v", req, ok)
	}
	c.SetGitStatus(git.Status{Files: []git.FileStatus{{Path: "main.go", Worktree: 'M', Unstaged: true}}})
	if len(c.git.commit.files) != 1 || c.git.commit.files[0].path != "main.go" {
		t.Fatalf("commit files = %#v", c.git.commit.files)
	}
}

func TestTileCommandOpensCommit(t *testing.T) {
	c, _ := newCore(t, "one\n")
	setTestGit(t, c, git.Status{Branch: "main"}, nil, nil)
	for {
		if _, ok := c.TakeGitRequest(); !ok {
			break
		}
	}
	keys(c, ":tile commit<CR>")
	if !c.commitOpen() || !c.commitFocused() {
		t.Fatal(":tile commit did not open the commit tile")
	}
}

func TestCommitCollapsedChipKeepsDraft(t *testing.T) {
	c, _ := newCore(t, "one\n")
	setTestGit(t, c, git.Status{Branch: "main", Files: []git.FileStatus{{Path: "main.go", Index: '.', Worktree: 'M', Unstaged: true}}}, nil, nil)
	for {
		if _, ok := c.TakeGitRequest(); !ok {
			break
		}
	}
	c.openCommit("draft message")
	c.FocusEditor()
	c.collapseTerminal(commitPanelID)
	if c.commitOpen() {
		t.Fatal("commit tile did not collapse")
	}
	var g ui.Grid
	c.Render(&g)
	start, found := -1, false
	for _, h := range c.collapsedHits {
		if h.id == commitPanelID {
			start, found = h.start, true
		}
	}
	if !found {
		t.Fatalf("collapsed hits = %#v", c.collapsedHits)
	}
	c.Mouse(Mouse{X: start, Y: c.h - 2, Action: Press})
	if !c.commitOpen() || !c.commitFocused() {
		t.Fatal("chip did not reopen the commit tile")
	}
	if got := string(c.git.commit.message); got != "draft message" {
		t.Fatalf("draft = %q", got)
	}
}

func TestCommitUntrackedDefaultAndColors(t *testing.T) {
	c, _ := newCore(t, "one\n")
	c.Resize(100, 24)
	status := git.Status{
		Branch: "main",
		Files: []git.FileStatus{
			{Path: "untracked.go", Index: '?', Worktree: '?', Untracked: true, Unstaged: true},
			{Path: "mod.go", Index: '.', Worktree: 'M', Unstaged: true},
			{Path: "staged.go", Index: 'A', Worktree: '.', Staged: true},
			{Path: "extra.go", Index: '?', Worktree: '?', Untracked: true, Unstaged: true},
			{Path: "deleted.go", Index: 'D', Worktree: '.', Staged: true},
		},
	}
	setTestGit(t, c, status, nil, nil)
	c.openCommit("")

	// Files are grouped: tracked changes first, then untracked.
	wantOrder := []string{"mod.go", "staged.go", "deleted.go", "untracked.go", "extra.go"}
	if len(c.git.commit.files) != len(wantOrder) {
		t.Fatalf("commit files = %+v, want %d", c.git.commit.files, len(wantOrder))
	}
	for i, wantPath := range wantOrder {
		if c.git.commit.files[i].path != wantPath {
			t.Fatalf("file[%d] = %q, want %q", i, c.git.commit.files[i].path, wantPath)
		}
	}

	// Rows include section headers: Changes (3) + 3 files + Untracked (2) + 2 files = 7 rows.
	if len(c.git.commit.rows) != 7 {
		t.Fatalf("commit rows = %+v, want 7", c.git.commit.rows)
	}
	if !c.git.commit.rows[0].header || c.git.commit.rows[0].label != "Changes (3)" {
		t.Fatalf("row[0] = %+v, want Changes (3) header", c.git.commit.rows[0])
	}
	if !c.git.commit.rows[4].header || c.git.commit.rows[4].label != "Untracked (2)" {
		t.Fatalf("row[4] = %+v, want Untracked (2) header", c.git.commit.rows[4])
	}
	// Initial selection lands on the first file row (index 1), not the header.
	if c.git.commit.selected != 1 {
		t.Fatalf("initial selected = %d, want 1", c.git.commit.selected)
	}

	wantIncluded := map[string]bool{
		"mod.go":       true,
		"staged.go":    true,
		"deleted.go":   true,
		"untracked.go": false,
		"extra.go":     false,
	}
	for _, f := range c.git.commit.files {
		if f.included != wantIncluded[f.path] {
			t.Fatalf("%s included = %v, want %v", f.path, f.included, wantIncluded[f.path])
		}
	}

	// Moving down across the Untracked header skips row 4 and lands on row 5 (untracked.go).
	c.commitMove(3)
	if c.git.commit.selected != 5 {
		t.Fatalf("selected after moving across Untracked header = %d, want 5", c.git.commit.selected)
	}

	// Render with focus on message so no row has reverse selection styling,
	// and verify header and file row colors.
	c.git.commit.focus = 1
	var g ui.Grid
	c.Render(&g)
	idx := c.terminalIndex(commitPanelID)
	if idx < 0 {
		t.Fatal("commit tile not open")
	}
	x, y, _, _ := c.terminalRect(idx)
	wantRowFg := map[int]ui.Color{
		0: c.theme.StatusDim.Fg,   // Changes (3)
		1: c.theme.GitModified.Fg, // mod.go
		2: c.theme.GitAdded.Fg,    // staged.go
		3: c.theme.GitDeleted.Fg,  // deleted.go
		4: c.theme.StatusDim.Fg,   // Untracked (2)
		5: c.theme.GitAdded.Fg,    // untracked.go
		6: c.theme.GitAdded.Fg,    // extra.go
	}
	for row, wantFg := range wantRowFg {
		if got := g.At(x+2, y+row).Style.Fg; got != wantFg {
			t.Errorf("row %d fg = %v, want %v", row, got, wantFg)
		}
	}

	// Clicking the Untracked (2) header checks both untracked files without changing tracked files.
	c.Mouse(Mouse{X: x + 2, Y: y + 4, Action: Press})
	if !c.git.commit.files[3].included || !c.git.commit.files[4].included {
		t.Fatalf("clicking Untracked header did not check untracked files: %+v", c.git.commit.files[3:])
	}
	if !c.git.commit.files[0].included {
		t.Fatal("clicking Untracked header modified tracked file inclusion")
	}
	// Clicking again unchecks both untracked files.
	c.Mouse(Mouse{X: x + 2, Y: y + 4, Action: Press})
	if c.git.commit.files[3].included || c.git.commit.files[4].included {
		t.Fatalf("second click on Untracked header did not uncheck untracked files: %+v", c.git.commit.files[3:])
	}

	// Manually checking one untracked file is preserved across status refreshes.
	c.git.commit.focus = 0
	c.git.commit.selected = 5 // untracked.go
	c.commitToggle()
	if !c.git.commit.files[3].included {
		t.Fatal("toggling untracked file did not check it")
	}
	c.SetGitStatus(status)
	if !c.git.commit.files[3].included {
		t.Fatal("status refresh reset manually checked untracked file")
	}
	if c.git.commit.selected != 5 {
		t.Fatalf("status refresh lost selected row: got %d, want 5", c.git.commit.selected)
	}
}

func TestCommitFileContextMenuStageUnstageExclude(t *testing.T) {
	c, _ := newCore(t, "one\n")
	c.Resize(100, 24)
	status := git.Status{
		Branch: "main",
		Files: []git.FileStatus{
			{Path: "mod.go", Index: '.', Worktree: 'M', Unstaged: true},
			{Path: "staged.go", Index: 'A', Worktree: '.', Staged: true},
			{Path: "untracked.go", Index: '?', Worktree: '?', Untracked: true, Unstaged: true},
		},
	}
	setTestGit(t, c, status, nil, nil)
	root := c.git.root
	c.openCommit("")
	for {
		if _, ok := c.TakeGitRequest(); !ok {
			break
		}
	}
	var g ui.Grid
	c.Render(&g)
	idx := c.terminalIndex(commitPanelID)
	if idx < 0 {
		t.Fatal("commit tile not open")
	}
	x, y, _, _ := c.terminalRect(idx)

	pickRowMenu := func(row int, label string) {
		t.Helper()
		c.Mouse(Mouse{X: x + 3, Y: y + row, Action: Context})
		if c.palette.kind != paletteCommitFile {
			t.Fatalf("row %d palette kind = %v, want paletteCommitFile", row, c.palette.kind)
		}
		mi := -1
		for i, it := range c.palette.items {
			if it.label == label {
				mi = i
				break
			}
		}
		if mi < 0 {
			t.Fatalf("row %d menu item %q not found in %+v", row, label, c.palette.items)
		}
		c.palette.selected = mi
		c.TerminalKey("<CR>")
	}

	// Row 0 is "Changes (2)" header: right-click must not open a file menu.
	c.Mouse(Mouse{X: x + 3, Y: y + 0, Action: Context})
	if c.palette.kind != 0 {
		t.Fatalf("right-click on section header opened palette %v", c.palette.kind)
	}

	// Row 4 is untracked.go -> "Stage (git add)" checks it and queues GitStageFile.
	pickRowMenu(4, "Stage (git add)")
	req, ok := c.TakeGitRequest()
	if !ok || req.Kind != GitStageFile || req.Path != filepath.Join(root, "untracked.go") {
		t.Fatalf("stage untracked req = (%+v, %v)", req, ok)
	}
	if !c.git.commit.files[2].included {
		t.Fatal("staging untracked file did not check it")
	}

	// Row 2 is staged.go -> "Unstage (git reset)" unchecks it and queues GitUnstageFile.
	pickRowMenu(2, "Unstage (git reset)")
	req, ok = c.TakeGitRequest()
	if !ok || req.Kind != GitUnstageFile || req.Path != filepath.Join(root, "staged.go") {
		t.Fatalf("unstage staged.go req = (%+v, %v)", req, ok)
	}
	if c.git.commit.files[1].included {
		t.Fatal("unstaging staged.go did not uncheck it")
	}

	// Row 1 is mod.go -> "Exclude from commit" unchecks it without running git;
	// then "Include in commit" checks it again.
	pickRowMenu(1, "Exclude from commit")
	if c.git.commit.files[0].included {
		t.Fatal("Exclude from commit did not uncheck mod.go")
	}
	if req, ok := c.TakeGitRequest(); ok {
		t.Fatalf("Exclude from commit unexpectedly queued git req %+v", req)
	}
	pickRowMenu(1, "Include in commit")
	if !c.git.commit.files[0].included {
		t.Fatal("Include in commit did not check mod.go")
	}
}

func TestGitLogAndShowView(t *testing.T) {
	c, _ := newCore(t, "one\n")
	setTestGit(t, c, git.Status{Branch: "main"}, nil, nil)
	for {
		if _, ok := c.TakeGitRequest(); !ok {
			break
		}
	}
	keys(c, ":git log<CR>")
	req, ok := c.TakeGitRequest()
	if !ok || req.Kind != GitLog {
		t.Fatalf("log request = %+v, ok=%v", req, ok)
	}
	c.SetGitLog([]git.Commit{
		{Hash: strings.Repeat("a", 40), Short: "aaaaaaa", Author: "Test", Subject: "second", Refs: "HEAD -> main", Time: time.Now()},
		{Hash: strings.Repeat("b", 40), Short: "bbbbbbb", Author: "Test", Subject: "first", Time: time.Now()},
	})
	var g ui.Grid
	c.Resize(160, 16) // wide enough for the git tile to show the full log line
	c.Render(&g)
	text := gridText(&g)
	if !strings.Contains(text, "aaaaaaa") || !strings.Contains(text, "second") {
		t.Fatalf("log view = %q", text)
	}
	c.Key("<CR>")
	req, ok = c.TakeGitRequest()
	if !ok || req.Kind != GitShow || req.Commit != strings.Repeat("a", 40) {
		t.Fatalf("show request = %+v, ok=%v", req, ok)
	}
	c.SetGitShow("aaaaaaa", []string{"commit aaaaaaa", "+added", "-removed"})
	c.Render(&g)
	if !strings.Contains(gridText(&g), "+added") {
		t.Fatalf("show view = %q", gridText(&g))
	}
	c.Key("<Esc>")
	if c.git.view.kind != gitViewLog {
		t.Fatalf("Esc did not return to the log: %v", c.git.view.kind)
	}
	c.Key("<Esc>")
	if c.git.view.kind != gitViewNone {
		t.Fatal("second Esc did not close the git view")
	}
}

func TestTileCommandOpensAndClosesGit(t *testing.T) {
	c, _ := newCore(t, "hello\n")
	setTestGit(t, c, git.Status{Branch: "main"}, nil, nil)
	for {
		if _, ok := c.TakeGitRequest(); !ok {
			break
		}
	}
	keys(c, ":tile git<CR>")
	if !c.gitOpen() || !c.gitFocused() {
		t.Fatal(":tile git did not open the git tile")
	}
	c.TakeGitRequest() // the log request
	c.FocusEditor()
	keys(c, ":tile close git<CR>")
	if c.gitOpen() {
		t.Fatal(":tile close git did not close the tile")
	}
}

func TestGitCollapsedChipReopens(t *testing.T) {
	c, _ := newCore(t, "hello\n")
	setTestGit(t, c, git.Status{Branch: "main"}, nil, nil)
	for {
		if _, ok := c.TakeGitRequest(); !ok {
			break
		}
	}
	c.openGitLog("")
	c.TakeGitRequest()
	c.FocusEditor()
	c.collapseTerminal(gitPanelID)
	var g ui.Grid
	c.Render(&g)
	if len(c.collapsedHits) != 1 || c.collapsedHits[0].id != gitPanelID {
		t.Fatalf("collapsed hits = %#v", c.collapsedHits)
	}
	hit := c.collapsedHits[0]
	c.Mouse(Mouse{X: hit.start, Y: c.h - 2, Action: Press})
	if !c.gitOpen() || !c.gitFocused() {
		t.Fatal("clicking the collapsed git chip did not reopen it")
	}
}

func gridText(g *ui.Grid) string {
	var b strings.Builder
	for y := 0; y < g.H; y++ {
		for x := 0; x < g.W; x++ {
			if ch := g.At(x, y).Ch; ch != 0 {
				b.WriteRune(ch)
			}
		}
		b.WriteByte('\n')
	}
	return b.String()
}

func findGitButton(t *testing.T, c *Core, action gitButtonAction) gitButtonHit {
	t.Helper()
	for _, btn := range c.git.buttons {
		if btn.action == action {
			return btn
		}
	}
	t.Fatalf("git button %d not found in %+v", action, c.git.buttons)
	return gitButtonHit{}
}

func TestGitTileToolbarButtonsAndNewBranchFromBase(t *testing.T) {
	c, _ := newCore(t, "hello\n")
	c.Resize(120, 24)
	setTestGit(t, c, git.Status{Branch: "feature"}, nil, nil)
	for {
		if _, ok := c.TakeGitRequest(); !ok {
			break
		}
	}
	c.openGitLog("")
	c.TakeGitRequest()
	c.UpdateGitBranches([]git.Branch{
		{Name: "feature", Current: true, Hash: "1111111", Subject: "wip"},
		{Name: "main", Hash: "2222222", Subject: "local main"},
		{Name: "origin/main", Remote: true, Hash: "3333333", Subject: "remote main"},
		{Name: "origin/master", Remote: true, Hash: "4444444", Subject: "remote master"},
	})
	var g ui.Grid
	c.Render(&g)

	// Click Fetch button.
	btn := findGitButton(t, c, gitBtnFetch)
	c.Mouse(Mouse{X: btn.x + 1, Y: btn.y, Action: Press})
	req, ok := c.TakeGitRequest()
	if !ok || req.Kind != GitFetch {
		t.Fatalf("fetch request = %+v, ok=%v", req, ok)
	}
	if c.git.busy == "" {
		t.Fatal("busy status not set during fetch")
	}
	c.SetGitBusy("")

	// Click Pull and Push buttons.
	btn = findGitButton(t, c, gitBtnPull)
	c.Mouse(Mouse{X: btn.x + 1, Y: btn.y, Action: Press})
	if req, ok = c.TakeGitRequest(); !ok || req.Kind != GitPull {
		t.Fatalf("pull request = %+v, ok=%v", req, ok)
	}
	btn = findGitButton(t, c, gitBtnPush)
	c.Mouse(Mouse{X: btn.x + 1, Y: btn.y, Action: Press})
	if req, ok = c.TakeGitRequest(); !ok || req.Kind != GitPush {
		t.Fatalf("push request = %+v, ok=%v", req, ok)
	}

	// Click +Branch: defaults to origin/main.
	btn = findGitButton(t, c, gitBtnNewBranch)
	c.Mouse(Mouse{X: btn.x + 1, Y: btn.y, Action: Press})
	if !c.git.branchForm.active || c.git.branchForm.base != "origin/main" {
		t.Fatalf("branch form = %+v", c.git.branchForm)
	}
	c.Render(&g)

	// Open the base branch dropdown by clicking the base button and select "main".
	baseBtn := findGitButton(t, c, gitBtnFormBase)
	c.Mouse(Mouse{X: baseBtn.x + 1, Y: baseBtn.y, Action: Press})
	if c.palette.kind != paletteGitBase {
		t.Fatalf("palette kind = %v, want paletteGitBase", c.palette.kind)
	}
	px, py, _, _ := c.paletteRect()
	mainRow := -1
	for i, item := range c.palette.items {
		if item.label == "main" {
			mainRow = i
			break
		}
	}
	if mainRow < 0 {
		t.Fatalf("main missing from base picker: %+v", c.palette.items)
	}
	c.Mouse(Mouse{X: px + 2, Y: py + 2 + mainRow, Action: Press})
	if c.git.branchForm.base != "main" {
		t.Fatalf("base after picker = %q, want main", c.git.branchForm.base)
	}
	c.Render(&g)

	// Type new branch name and click Create.
	for _, k := range []string{"f", "e", "a", "t", "/", "u", "i"} {
		c.Key(k)
	}
	createBtn := findGitButton(t, c, gitBtnFormCreate)
	c.Mouse(Mouse{X: createBtn.x + 1, Y: createBtn.y, Action: Press})
	req, ok = c.TakeGitRequest()
	if !ok || req.Kind != GitCreateBranch || req.Branch != "feat/ui" || req.Base != "main" {
		t.Fatalf("create branch request = %+v, ok=%v", req, ok)
	}
	if c.git.branchForm.active {
		t.Fatal("branch form stayed active after Create")
	}
}

func TestGitTileBranchesViewAndMouseActions(t *testing.T) {
	c, _ := newCore(t, "hello\n")
	c.Resize(120, 24)
	setTestGit(t, c, git.Status{Branch: "main"}, nil, nil)
	for {
		if _, ok := c.TakeGitRequest(); !ok {
			break
		}
	}
	var g ui.Grid
	c.Render(&g)

	// Clicking the git branch badge in the editor status bar opens Branches view.
	if c.gitStatusEnd <= c.gitStatusStart {
		t.Fatalf("git status hit not recorded: %d..%d", c.gitStatusStart, c.gitStatusEnd)
	}
	originX, _, _, _ := c.editorArea()
	c.Mouse(Mouse{X: originX + c.gitStatusStart, Y: c.h - 2, Action: Press})
	if !c.gitOpen() || c.git.view.kind != gitViewBranches {
		t.Fatalf("status click did not open git branches tile: open=%v kind=%v", c.gitOpen(), c.git.view.kind)
	}
	c.TakeGitRequest()
	c.SetGitBranches([]git.Branch{
		{Name: "main", Current: true, Hash: "1111111", Subject: "main head"},
		{Name: "old", Hash: "2222222", Subject: "old branch"},
		{Name: "origin/main", Remote: true, Hash: "3333333", Subject: "remote main"},
	})
	if c.palette.kind != 0 {
		t.Fatalf("SetGitBranches unexpectedly opened modal palette %v in tile mode", c.palette.kind)
	}
	c.Render(&g)

	// Select "old" by moving down once (from current "main") and click Delete.
	c.Key("j")
	b, ok := c.selectedBranch()
	if !ok || b.Name != "old" {
		t.Fatalf("selected branch = %+v, ok=%v", b, ok)
	}
	c.Render(&g)
	delBtn := findGitButton(t, c, gitBtnBranchDelete)
	c.Mouse(Mouse{X: delBtn.x + 1, Y: delBtn.y, Action: Press})
	if c.palette.kind != paletteGitDeleteBranch {
		t.Fatalf("delete confirmation palette = %v", c.palette.kind)
	}
	px, py, _, _ := c.paletteRect()
	c.Mouse(Mouse{X: px + 2, Y: py + 2, Action: Press}) // Delete (-d)
	req, ok := c.TakeGitRequest()
	if !ok || req.Kind != GitDeleteBranch || req.Branch != "old" || req.Force {
		t.Fatalf("delete branch request = %+v, ok=%v", req, ok)
	}

	// Move down to origin/main (skipping the "Remote" header automatically) and click +Branch from.
	c.Key("j")
	b, ok = c.selectedBranch()
	if !ok || b.Name != "origin/main" {
		t.Fatalf("selected branch after skipping Remote header = %+v, ok=%v", b, ok)
	}
	c.Render(&g)
	newFromBtn := findGitButton(t, c, gitBtnBranchNewFrom)
	c.Mouse(Mouse{X: newFromBtn.x + 1, Y: newFromBtn.y, Action: Press})
	if !c.git.branchForm.active || c.git.branchForm.base != "origin/main" {
		t.Fatalf("branch form from origin/main = %+v", c.git.branchForm)
	}
	c.Render(&g)
	cancelBtn := findGitButton(t, c, gitBtnFormCancel)
	c.Mouse(Mouse{X: cancelBtn.x + 1, Y: cancelBtn.y, Action: Press})
	if c.git.branchForm.active {
		t.Fatal("Cancel button did not close branch form")
	}

	// Merge selected branch via button.
	c.Render(&g)
	mergeBtn := findGitButton(t, c, gitBtnBranchMerge)
	c.Mouse(Mouse{X: mergeBtn.x + 1, Y: mergeBtn.y, Action: Press})
	if req, ok = c.TakeGitRequest(); !ok || req.Kind != GitMergeBranch || req.Branch != "origin/main" {
		t.Fatalf("merge request = %+v, ok=%v", req, ok)
	}
}

func TestGitCommandsExtended(t *testing.T) {
	c, _ := newCore(t, "hello\n")
	setTestGit(t, c, git.Status{Branch: "main"}, nil, nil)
	for {
		if _, ok := c.TakeGitRequest(); !ok {
			break
		}
	}
	cases := []struct {
		cmd  string
		want GitRequest
	}{
		{":git fetch<CR>", GitRequest{Kind: GitFetch}},
		{":git pull<CR>", GitRequest{Kind: GitPull}},
		{":git push<CR>", GitRequest{Kind: GitPush}},
		{":git branch feat origin/main<CR>", GitRequest{Kind: GitCreateBranch, Branch: "feat", Base: "origin/main"}},
		{":git branch -d old<CR>", GitRequest{Kind: GitDeleteBranch, Branch: "old", Force: false}},
		{":git branch -D old<CR>", GitRequest{Kind: GitDeleteBranch, Branch: "old", Force: true}},
		{":git merge other<CR>", GitRequest{Kind: GitMergeBranch, Branch: "other"}},
		{":git rebase main<CR>", GitRequest{Kind: GitRebaseBranch, Branch: "main"}},
	}
	for _, tc := range cases {
		keys(c, tc.cmd)
		req, ok := c.TakeGitRequest()
		if !ok || req.Kind != tc.want.Kind || req.Branch != tc.want.Branch || req.Base != tc.want.Base || req.Force != tc.want.Force {
			t.Fatalf("%s -> %+v (ok=%v), want %+v", tc.cmd, req, ok, tc.want)
		}
	}
}

func TestGitTileRenderDoesNotAllocate(t *testing.T) {
	c, _ := newCore(t, "one\ntwo\nthree\n")
	c.Resize(120, 24)
	setTestGit(t, c, git.Status{Branch: "main", Ahead: 1, Behind: 2}, nil, nil)
	c.openGitLog("")
	c.SetGitLog([]git.Commit{
		{Hash: strings.Repeat("a", 40), Short: "aaaaaaa", Author: "Test", Subject: "commit", Refs: "HEAD -> main"},
	})
	c.UpdateGitBranches([]git.Branch{
		{Name: "main", Current: true, Hash: "aaaaaaa", Subject: "commit"},
		{Name: "origin/main", Remote: true, Hash: "aaaaaaa", Subject: "commit"},
	})
	var g ui.Grid
	c.Render(&g)
	if n := testing.AllocsPerRun(50, func() { c.Render(&g) }); n != 0 {
		t.Fatalf("git tile log Render allocated %.2f times per frame", n)
	}
	c.openGitBranchesTile()
	c.Render(&g)
	if n := testing.AllocsPerRun(50, func() { c.Render(&g) }); n != 0 {
		t.Fatalf("git tile branches Render allocated %.2f times per frame", n)
	}
	c.openGitBranchForm("origin/main")
	c.Key("f")
	c.Key("e")
	c.Key("a")
	c.Key("t")
	c.Render(&g)
	if n := testing.AllocsPerRun(50, func() { c.Render(&g) }); n != 0 {
		t.Fatalf("git tile branch form Render allocated %.2f times per frame", n)
	}
}

func TestCommitFilenameClickOpensDiff(t *testing.T) {
	for _, tc := range []struct {
		name   string
		file   git.FileStatus
		staged bool
	}{
		{name: "unstaged", file: git.FileStatus{Path: "mod.go", Index: '.', Worktree: 'M', Unstaged: true}},
		{name: "staged", file: git.FileStatus{Path: "staged.go", Index: 'A', Worktree: '.', Staged: true}, staged: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, _ := newCore(t, "one\n")
			c.Resize(100, 24)
			setTestGit(t, c, git.Status{Branch: "main", Files: []git.FileStatus{tc.file}}, nil, nil)
			root := c.git.root
			c.openCommit("")
			for {
				if _, ok := c.TakeGitRequest(); !ok {
					break
				}
			}
			var g ui.Grid
			c.Render(&g)
			idx := c.terminalIndex(commitPanelID)
			x, y, _, _ := c.terminalRect(idx)

			c.Mouse(Mouse{X: x + 2, Y: y + 1, Action: Press})
			if c.git.commit.files[0].included {
				t.Fatal("checkbox click did not toggle inclusion")
			}
			if _, ok := c.TakeGitRequest(); ok {
				t.Fatal("checkbox click opened a diff")
			}

			pathX := x + 8 + ui.TextWidth(tc.file.Label())
			c.Mouse(Mouse{X: pathX, Y: y + 1, Action: Press})
			req, ok := c.TakeGitRequest()
			if !ok || req.Kind != GitDiff || req.Path != filepath.Join(root, tc.file.Path) || req.Staged != tc.staged {
				t.Fatalf("diff request = (%+v, %v), want staged=%v", req, ok, tc.staged)
			}
		})
	}
}

func TestCommitRemembersLastMessageInSession(t *testing.T) {
	c, _ := newCore(t, "one\n")
	setTestGit(t, c, git.Status{
		Branch: "main",
		Files:  []git.FileStatus{{Path: "main.go", Index: '.', Worktree: 'M', Unstaged: true}},
	}, nil, nil)

	// Fresh session starts with an empty message.
	keys(c, ":git commit<CR>")
	if got := string(c.git.commit.message); got != "" {
		t.Fatalf("initial commit message = %q, want empty", got)
	}

	// Failed commit does not store a last message.
	c.Key("<Tab>")
	for _, k := range []string{"f", "a", "i", "l"} {
		c.Key(k)
	}
	c.Key("<C-s>")
	c.CommitFailed(errors.New("hook rejected"))
	c.Key("<Esc>")

	keys(c, ":git commit<CR>")
	if got := string(c.git.commit.message); got != "" {
		t.Fatalf("message after failed commit = %q, want empty", got)
	}

	// Successful commit stores the trimmed message (including multiple lines).
	c.Key("<Tab>")
	for _, k := range []string{"f", "i", "x", ":", " ", "a", "<CR>", "d", "e", "t", "a", "i", "l"} {
		c.Key(k)
	}
	c.Key("<C-s>")
	req, ok := c.TakeGitRequest()
	if !ok || req.Kind != GitCommit || req.Message != "fix: a\ndetail" {
		t.Fatalf("commit request = (%+v, %v)", req, ok)
	}
	c.CommitSucceeded("1111111111111111111111111111111111111111")

	// Next open without -m pre-fills the last successful commit message.
	keys(c, ":git commit<CR>")
	if got := string(c.git.commit.message); got != "fix: a\ndetail" {
		t.Fatalf("prefilled message = %q, want %q", got, "fix: a\ndetail")
	}

	// Editing and cancelling with Esc discards the draft without losing the remembered message.
	c.Key("<Tab>")
	c.Key("<C-u>")
	c.Key("x")
	c.Key("<Esc>")
	keys(c, ":git commit<CR>")
	if got := string(c.git.commit.message); got != "fix: a\ndetail" {
		t.Fatalf("message after Esc cancel = %q, want %q", got, "fix: a\ndetail")
	}
	c.Key("<Esc>")

	// Explicit -m overrides the pre-filled message without replacing it until committed.
	keys(c, ":git commit -m override<CR>")
	if got := string(c.git.commit.message); got != "override" {
		t.Fatalf("explicit -m message = %q, want %q", got, "override")
	}
	c.Key("<Esc>")
	keys(c, ":git commit<CR>")
	if got := string(c.git.commit.message); got != "fix: a\ndetail" {
		t.Fatalf("message after cancelled -m = %q, want %q", got, "fix: a\ndetail")
	}

	// Even if the user presses Esc while a commit is in flight, success still remembers it.
	c.Key("<Tab>")
	c.Key("<C-u>")
	for _, k := range []string{"s", "e", "c", "o", "n", "d"} {
		c.Key(k)
	}
	c.Key("<C-s>")
	if _, ok := c.TakeGitRequest(); !ok {
		t.Fatal("expected GitCommit request")
	}
	c.Key("<Esc>")
	c.CommitSucceeded("2222222222222222222222222222222222222222")

	keys(c, ":git commit<CR>")
	if got := string(c.git.commit.message); got != "second" {
		t.Fatalf("message after in-flight Esc + success = %q, want %q", got, "second")
	}
	c.Key("<Esc>")

	// Switching git repo resets the remembered message.
	c.SetGitRepo(t.TempDir())
	c.openCommit("")
	if got := string(c.git.commit.message); got != "" {
		t.Fatalf("message after SetGitRepo = %q, want empty", got)
	}
}
