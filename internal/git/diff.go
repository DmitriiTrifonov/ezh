package git

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// DiffMode selects what a diff is computed against.
type DiffMode uint8

const (
	DiffWorktree DiffMode = iota // worktree vs index
	DiffStaged                   // index vs HEAD
	DiffHead                     // worktree vs HEAD
)

// Line is one line of a unified diff. Kind is ' ', '+' or '-' (and '\\' for
// the no-newline marker). Text never includes the marker itself.
type Line struct {
	Kind byte
	Text string
}

// Hunk is one @@ block with the paths needed to turn it into a patch.
type Hunk struct {
	Path     string // new path, repository-relative
	OldPath  string // old path, repository-relative
	OldStart int
	OldLines int
	NewStart int
	NewLines int
	Section  string
	Lines    []Line
}

// FileDiff is every hunk git reported for one file.
type FileDiff struct {
	Path    string
	OldPath string
	Hunks   []Hunk
}

// Diff returns parsed diffs. An empty path asks for every changed file.
func (r *Repo) Diff(ctx context.Context, path string, mode DiffMode) ([]FileDiff, error) {
	args := []string{"diff", "--no-color", "--no-ext-diff", "--unified=3"}
	switch mode {
	case DiffStaged:
		args = append(args, "--cached")
	case DiffHead:
		if r.HasHead(ctx) {
			args = append(args, "HEAD")
		}
	}
	if path != "" {
		args = append(args, "--", path)
	}
	out, err := r.output(ctx, args...)
	if err != nil {
		return nil, err
	}
	return ParseDiff(out), nil
}

// DiffText returns the raw unified diff for callers that just show it.
func (r *Repo) DiffText(ctx context.Context, path string, mode DiffMode) (string, error) {
	args := []string{"diff", "--no-color", "--no-ext-diff", "--unified=3"}
	switch mode {
	case DiffStaged:
		args = append(args, "--cached")
	case DiffHead:
		if r.HasHead(ctx) {
			args = append(args, "HEAD")
		}
	}
	if path != "" {
		args = append(args, "--", path)
	}
	out, err := r.output(ctx, args...)
	return string(out), err
}

// DiffRefs returns the raw unified diff between two git refs. An empty refB
// compares refA with the worktree; path limits the diff to one repository-
// relative file. Refs are passed as separate arguments, never through a shell.
func (r *Repo) DiffRefs(ctx context.Context, refA, refB, path string) (string, error) {
	if strings.HasPrefix(refA, "-") || strings.HasPrefix(refB, "-") {
		return "", errors.New("diff ref must not start with '-'")
	}
	args := []string{"diff", "--no-color", "--no-ext-diff", "--unified=3"}
	if refA != "" {
		args = append(args, refA)
	}
	if refB != "" {
		args = append(args, refB)
	}
	if path != "" {
		args = append(args, "--", path)
	}
	out, err := r.output(ctx, args...)
	return string(out), err
}

// ParseDiff parses a unified diff produced by git diff.
func ParseDiff(out []byte) []FileDiff {
	var files []FileDiff
	var file *FileDiff
	var hunk *Hunk
	flushHunk := func() {
		if file != nil && hunk != nil {
			file.Hunks = append(file.Hunks, *hunk)
			hunk = nil
		}
	}
	flushFile := func() {
		flushHunk()
		if file != nil {
			files = append(files, *file)
			file = nil
		}
	}
	scanner := bufio.NewScanner(bytes.NewReader(out))
	scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)
	for scanner.Scan() {
		line := scanner.Text()
		switch {
		case strings.HasPrefix(line, "diff --git "):
			flushFile()
			oldPath, newPath := parseDiffPaths(strings.TrimPrefix(line, "diff --git "))
			file = &FileDiff{Path: newPath, OldPath: oldPath}
		case file == nil:
			continue
		case strings.HasPrefix(line, "@@"):
			flushHunk()
			start, ok := parseHunkHeader(line)
			if !ok {
				continue
			}
			hunk = &Hunk{
				Path: file.Path, OldPath: file.OldPath,
				OldStart: start[0], OldLines: start[1], NewStart: start[2], NewLines: start[3],
			}
			if end := strings.Index(line[2:], "@@"); end >= 0 {
				hunk.Section = strings.TrimSpace(line[2+end+2:])
			}
		case hunk != nil:
			if line == "" {
				// git may print an empty context line without a marker in
				// some hand-written patches; a real context line is " ".
				hunk.Lines = append(hunk.Lines, Line{Kind: ' ', Text: ""})
				continue
			}
			if line[0] == '\\' {
				hunk.Lines = append(hunk.Lines, Line{Kind: '\\', Text: strings.TrimSpace(line[1:])})
				continue
			}
			if line[0] == '+' || line[0] == '-' || line[0] == ' ' {
				hunk.Lines = append(hunk.Lines, Line{Kind: line[0], Text: line[1:]})
			}
		}
	}
	flushFile()
	return files
}

func parseDiffPaths(rest string) (oldPath, newPath string) {
	// Paths may contain spaces; git quotes only unusual names, and
	// core.quotepath=false keeps UTF-8 readable. The common form is
	// "a/path b/path".
	if i := strings.LastIndex(rest, " b/"); i >= 0 {
		oldPath, newPath = rest[:i], rest[i+1:]
		if strings.HasPrefix(oldPath, "a/") {
			oldPath = oldPath[2:]
		}
		if strings.HasPrefix(newPath, "b/") {
			newPath = newPath[2:]
		}
		return oldPath, newPath
	}
	return "", ""
}

// parseHunkHeader parses "@@ -1,2 +3,4 @@ section" into old start, old
// count, new start and new count.
func parseHunkHeader(line string) ([4]int, bool) {
	var out [4]int
	rest := strings.TrimPrefix(line, "@@ ")
	end := strings.Index(rest, " @@")
	if end < 0 {
		return out, false
	}
	fields := strings.Fields(rest[:end])
	if len(fields) != 2 || !strings.HasPrefix(fields[0], "-") || !strings.HasPrefix(fields[1], "+") {
		return out, false
	}
	oldStart, oldLines, ok := parseRange(fields[0][1:])
	if !ok {
		return out, false
	}
	newStart, newLines, ok := parseRange(fields[1][1:])
	if !ok {
		return out, false
	}
	return [4]int{oldStart, oldLines, newStart, newLines}, true
}

func parseRange(s string) (start, count int, ok bool) {
	left, right, has := strings.Cut(s, ",")
	start, err := strconv.Atoi(left)
	if err != nil {
		return 0, 0, false
	}
	count = 1
	if has {
		count, err = strconv.Atoi(right)
		if err != nil {
			return 0, 0, false
		}
	}
	return start, count, true
}

// Patch renders one hunk as a git patch that can be applied to the index or
// reversed in the worktree.
func (h Hunk) Patch() []byte {
	oldPath := h.OldPath
	if oldPath == "" {
		oldPath = h.Path
	}
	var b strings.Builder
	fmt.Fprintf(&b, "diff --git a/%s b/%s\n", oldPath, h.Path)
	if h.OldLines == 0 {
		b.WriteString("--- /dev/null\n")
	} else {
		fmt.Fprintf(&b, "--- a/%s\n", oldPath)
	}
	if h.NewLines == 0 {
		b.WriteString("+++ /dev/null\n")
	} else {
		fmt.Fprintf(&b, "+++ b/%s\n", h.Path)
	}
	fmt.Fprintf(&b, "@@ -%d,%d +%d,%d @@", h.OldStart, h.OldLines, h.NewStart, h.NewLines)
	if h.Section != "" {
		b.WriteString(" ")
		b.WriteString(h.Section)
	}
	b.WriteString("\n")
	for _, line := range h.Lines {
		if line.Kind == '\\' {
			b.WriteString("\\ ")
			b.WriteString(line.Text)
			b.WriteString("\n")
			continue
		}
		b.WriteByte(line.Kind)
		b.WriteString(line.Text)
		b.WriteString("\n")
	}
	return []byte(b.String())
}

// StageHunk applies one worktree-vs-index hunk to the index.
func (r *Repo) StageHunk(ctx context.Context, hunk Hunk) error {
	_, err := r.writeInput(ctx, hunk.Patch(), "apply", "--cached", "--whitespace=nowarn", "-")
	return err
}

// RevertHunk reverses one worktree-vs-index hunk in the worktree.
func (r *Repo) RevertHunk(ctx context.Context, hunk Hunk) error {
	_, err := r.writeInput(ctx, hunk.Patch(), "apply", "--reverse", "--whitespace=nowarn", "-")
	return err
}

// StageFile stages every change in path.
func (r *Repo) StageFile(ctx context.Context, path string) error {
	_, err := r.write(ctx, "add", "--", path)
	return err
}

// UnstageFile removes path from the index without touching the worktree.
func (r *Repo) UnstageFile(ctx context.Context, path string) error {
	if r.HasHead(ctx) {
		_, err := r.write(ctx, "restore", "--staged", "--", path)
		return err
	}
	_, err := r.write(ctx, "rm", "--cached", "-q", "--", path)
	return err
}
