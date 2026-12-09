package core

import (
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
