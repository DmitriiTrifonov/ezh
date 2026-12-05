package core

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DmitriiTrifonov/ezh/internal/git"
	"github.com/DmitriiTrifonov/ezh/internal/merge"
	"github.com/DmitriiTrifonov/ezh/internal/ui"
)

const conflictText = "start\n<<<<<<< HEAD\nours\n=======\ntheirs\n>>>>>>> feature\nend\n"

func openTestMerge(t *testing.T, content string) (*Core, string) {
	t.Helper()
	c, path := newCore(t, content)
	setTestGit(t, c, git.Status{
		Branch: "main",
		Files:  []git.FileStatus{{Path: "main.go", Index: 'U', Worktree: 'U', Unstaged: true, Conflicted: true}},
	}, nil, nil)
	for {
		if _, ok := c.TakeGitRequest(); !ok {
			break
		}
	}
	keys(c, ":git merge<CR>")
	if !c.merge.active {
		msg, _ := c.Message()
		t.Fatalf("merge view did not open: %s", msg)
	}
	return c, path
}

func TestMergeChooseAndStage(t *testing.T) {
	c, path := openTestMerge(t, conflictText)
	if len(c.merge.choices) != 1 || c.merge.selected != 0 {
		t.Fatalf("merge state = %+v", c.merge)
	}
	lines, _ := rows(c)
	grid := strings.Join(lines, "\n")
	for _, want := range []string{"OURS", "RESULT", "THEIRS", "ours", "theirs"} {
		if !strings.Contains(grid, want) {
			t.Fatalf("merge view misses %q:\n%s", want, grid)
		}
	}

	c.Key("o")
	if c.merge.choices[0] != merge.Ours {
		t.Fatalf("choice = %v", c.merge.choices[0])
	}
	if !strings.Contains(c.merge.status, "resolved") {
		t.Fatalf("status = %q", c.merge.status)
	}
	c.Key("<C-s>")
	if c.merge.active {
		t.Fatalf("merge view stayed open: %q", c.merge.err)
	}
	if msg, _ := c.Message(); !strings.Contains(msg, "resolved 1 conflict") {
		t.Fatalf("message after apply = %q", msg)
	}
	if got := text(c); got != "start\nours\nend\n" {
		t.Fatalf("buffer = %q", got)
	}
	if got := readFile(t, path); got != "start\nours\nend\n" {
		t.Fatalf("file = %q", got)
	}
	req, ok := c.TakeGitRequest()
	if !ok || req.Kind != GitStageFile || req.Path != path {
		t.Fatalf("stage request = %+v, ok=%v", req, ok)
	}
}

func TestMergeNavigationUndoAndUnresolvedApply(t *testing.T) {
	content := "a\n<<<<<<< HEAD\none\n=======\nONE\n>>>>>>> topic\nm\n<<<<<<< HEAD\ntwo\n=======\nTWO\n>>>>>>> topic\nz\n"
	c, _ := openTestMerge(t, content)
	if c.merge.selected != 0 {
		t.Fatalf("selected = %d", c.merge.selected)
	}
	c.Key("n")
	if c.merge.selected != 1 {
		t.Fatalf("n selected %d", c.merge.selected)
	}
	c.Key("p")
	if c.merge.selected != 0 {
		t.Fatalf("p selected %d", c.merge.selected)
	}
	c.Key("o")
	if c.merge.selected != 1 || c.merge.choices[0] != merge.Ours || c.merge.choices[1] != merge.Unresolved {
		t.Fatalf("after ours: %+v", c.merge)
	}
	c.Key("t")
	if c.merge.unresolved() != 0 {
		t.Fatalf("unresolved = %d", c.merge.unresolved())
	}
	c.Key("u")
	if c.merge.unresolved() != 1 {
		t.Fatalf("u did not unresolve: %+v", c.merge.choices)
	}
	before := text(c)
	c.Key("<C-s>")
	if !c.merge.active || !strings.Contains(c.merge.err, "unresolved") {
		t.Fatalf("apply with unresolved conflicts: active=%v err=%q", c.merge.active, c.merge.err)
	}
	if text(c) != before {
		t.Fatal("buffer changed despite unresolved conflicts")
	}
	c.Key("<Esc>")
	if c.merge.active {
		t.Fatal("Esc did not close the merge view")
	}
	if text(c) != before {
		t.Fatal("closing the merge view changed the buffer")
	}
}

func TestMergeBothAndRenderDoesNotAllocate(t *testing.T) {
	c, _ := openTestMerge(t, conflictText)
	c.Key("b")
	if c.merge.choices[0] != merge.Both {
		t.Fatalf("choice = %v", c.merge.choices[0])
	}
	c.Resize(90, 20)
	var g ui.Grid
	c.Render(&g)
	if n := testing.AllocsPerRun(50, func() { c.Render(&g) }); n != 0 {
		t.Fatalf("merge Render allocated %.2f times per frame", n)
	}
	c.Key("<C-s>")
	if got := text(c); got != "start\nours\ntheirs\nend\n" {
		t.Fatalf("both text = %q", got)
	}
}

func TestMergeRejectsStaleBuffer(t *testing.T) {
	c, _ := openTestMerge(t, conflictText)
	c.Key("o")
	if _, err := c.EditAt(c.doc.buf.Version(), 0, 0, "agent ", AuthorAgent); err != nil {
		t.Fatal(err)
	}
	c.Key("<C-s>")
	if !c.merge.active || !strings.Contains(c.merge.err, "changed") {
		t.Fatalf("stale apply: active=%v err=%q", c.merge.active, c.merge.err)
	}
	if !strings.Contains(text(c), "agent start") {
		t.Fatalf("agent edit was overwritten: %q", text(c))
	}
}

func TestGitStatusConflictOpensMerge(t *testing.T) {
	c, _ := newCore(t, conflictText)
	setTestGit(t, c, git.Status{Branch: "main", Files: []git.FileStatus{
		{Path: "main.go", Index: 'U', Worktree: 'U', Unstaged: true, Conflicted: true},
	}}, nil, nil)
	for {
		if _, ok := c.TakeGitRequest(); !ok {
			break
		}
	}
	keys(c, ":git status<CR>")
	if c.palette.kind != paletteGitStatus || c.palette.items[0].action != paletteActionMerge {
		t.Fatalf("status palette = %+v", c.palette.items)
	}
	c.Key("<CR>")
	if !c.merge.active {
		msg, _ := c.Message()
		t.Fatalf("conflict status did not open merge: %s", msg)
	}
}

func TestOpenMergePath(t *testing.T) {
	c, _ := newCore(t, "package main\n")
	setTestGit(t, c, git.Status{Branch: "main"}, nil, nil)
	dir := filepath.Dir(c.doc.Path)
	plain := filepath.Join(dir, "plain.go")
	conflicted := filepath.Join(dir, "conflicted.go")
	if err := os.WriteFile(plain, []byte("package main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(conflicted, []byte(conflictText), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := c.OpenMerge(plain); err == nil || !strings.Contains(err.Error(), "no conflict markers") {
		t.Fatalf("OpenMerge(plain) = %v", err)
	}
	if c.merge.active {
		t.Fatal("a file without markers opened the merge view")
	}
	if err := c.OpenMerge(conflicted); err != nil {
		t.Fatalf("OpenMerge(conflicted): %v", err)
	}
	if !c.merge.active || c.doc.Path != conflicted {
		t.Fatalf("merge active=%v path=%q, want %q", c.merge.active, c.doc.Path, conflicted)
	}
	if len(c.merge.choices) != 1 {
		t.Fatalf("choices = %+v", c.merge.choices)
	}
}

func TestMergeParseErrorKeepsBuffer(t *testing.T) {
	c, _ := newCore(t, "<<<<<<< HEAD\nours\n")
	setTestGit(t, c, git.Status{Branch: "main"}, nil, nil)
	for {
		if _, ok := c.TakeGitRequest(); !ok {
			break
		}
	}
	keys(c, ":git merge<CR>")
	if c.merge.active {
		t.Fatal("malformed conflicts opened the merge view")
	}
	if msg, isErr := c.Message(); !isErr || !strings.Contains(msg, "merge") {
		t.Fatalf("message = %q, err=%v", msg, isErr)
	}
}
