package core

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/DmitriiTrifonov/ezh/internal/ui"
)

// diffRow is one line of the side-by-side diff display. kind is 'f' for a
// file header, '@' for a hunk header, ' ' for a context line, '-' for a line
// only in the old text, '+' for a line only in the new text and 'x' for a
// paired change shown in both columns.
type diffRow struct {
	kind        byte
	left, right string
}

var diffViewOptions = []string{"]h/[h hunk", "Tab view", "q close"}

// diffContext is the number of unchanged lines shown around a change.
const diffContext = 3

// UnifiedDiffLines formats a unified diff between two texts with three lines
// of context and real @@ headers. The server calls it off the core goroutine
// so comparing files or buffers never blocks editing.
func UnifiedDiffLines(oldLabel, newLabel, oldText, newText string) []string {
	return formatUnified(lineDiff(oldText, newText), oldLabel, newLabel)
}

// formatUnified renders line diff ops as a unified diff.
func formatUnified(ops []diffOp, oldLabel, newLabel string) []string {
	out := make([]string, 0, len(ops)+2*diffContext+16)
	out = append(out, "--- "+oldLabel, "+++ "+newLabel)
	oldPos, newPos := 1, 1
	i := 0
	for i < len(ops) {
		if ops[i].kind == ' ' {
			oldPos++
			newPos++
			i++
			continue
		}
		// One hunk: up to diffContext lines of context before and after,
		// merging runs separated by at most 2*diffContext unchanged lines.
		start := max(i-diffContext, 0)
		oldStart := oldPos - (i - start)
		newStart := newPos - (i - start)
		end := i
		ctxRun := 0
		for end < len(ops) {
			if ops[end].kind == ' ' {
				ctxRun++
				if ctxRun >= 2*diffContext+1 {
					break
				}
			} else {
				ctxRun = 0
			}
			end++
		}
		if ctxRun > diffContext {
			end -= ctxRun - diffContext
		}
		var oldCount, newCount int
		for _, op := range ops[start:end] {
			if op.kind != '+' {
				oldCount++
			}
			if op.kind != '-' {
				newCount++
			}
		}
		out = append(out, fmt.Sprintf("@@ -%d,%d +%d,%d @@", oldStart, oldCount, newStart, newCount))
		for _, op := range ops[start:end] {
			out = append(out, string(op.kind)+op.line)
		}
		for k := i; k < end; k++ {
			if ops[k].kind != '-' {
				newPos++
			}
			if ops[k].kind != '+' {
				oldPos++
			}
		}
		i = end
	}
	return out
}

// SetDiffView opens the general diff view from unified diff lines. The lines
// may come from git (refs) or from UnifiedDiffLines (files, buffer vs disk);
// parsing only scans the lines once, so opening never waits on a parse.
func (c *Core) SetDiffView(title string, lines []string) {
	c.review = reviewState{
		kind:    reviewDiff,
		title:   title,
		status:  " DIFF " + title,
		options: diffViewOptions,
	}
	c.buildDiffView(lines)
	c.detachPrefix = false
}

// buildDiffView splits unified diff lines into hunks for both display modes.
// hunks[i].dispStart/dispEnd index the unified lines; sideStart/sideEnd index
// the paired side-by-side rows.
func (c *Core) buildDiffView(lines []string) {
	c.review.lines = c.review.lines[:0]
	c.review.rows = c.review.rows[:0]
	c.review.hunks = c.review.hunks[:0]
	hunkStart := -1
	for i, line := range lines {
		if strings.HasPrefix(line, "@@") {
			if hunkStart >= 0 {
				c.review.hunks[len(c.review.hunks)-1].dispEnd = i
			}
			c.review.hunks = append(c.review.hunks, changesetHunk{dispStart: i})
			hunkStart = i
		}
	}
	if hunkStart >= 0 {
		c.review.hunks[len(c.review.hunks)-1].dispEnd = len(lines)
	}
	if len(c.review.hunks) == 0 {
		c.review.lines = append(c.review.lines, "(no changes)")
		c.review.rows = append(c.review.rows, diffRow{kind: ' ', left: "(no changes)", right: "(no changes)"})
		return
	}
	// The unified view shows the raw diff lines verbatim; the hunk indices
	// (dispStart/dispEnd) point into this copy.
	c.review.lines = append(c.review.lines, lines...)
	// Side-by-side rows: file headers, then one "@@ hunk i/n @@" header per
	// hunk with its body paired into old/new columns.
	first := c.review.hunks[0].dispStart
	for _, line := range lines[:first] {
		c.review.rows = append(c.review.rows, diffRow{kind: 'f', left: line, right: line})
	}
	for hi := range c.review.hunks {
		h := &c.review.hunks[hi]
		h.sideStart = len(c.review.rows)
		c.review.rows = append(c.review.rows, diffRow{kind: '@', left: fmt.Sprintf("@@ hunk %d/%d @@", hi+1, len(c.review.hunks))})
		i := h.dispStart + 1
		for i < h.dispEnd {
			line := lines[i]
			if strings.HasPrefix(line, `\ `) {
				i++
				continue
			}
			if isDiffMetaLine(line) {
				c.review.rows = append(c.review.rows, diffRow{kind: 'f', left: line, right: line})
				i++
				continue
			}
			if len(line) == 0 || line[0] == ' ' {
				text := line
				if len(text) > 0 {
					text = line[1:]
				}
				c.review.rows = append(c.review.rows, diffRow{kind: ' ', left: text, right: text})
				i++
				continue
			}
			if line[0] != '-' && line[0] != '+' {
				c.review.rows = append(c.review.rows, diffRow{kind: 'f', left: line, right: line})
				i++
				continue
			}
			// Collect one run of changed lines, then pair the old and new
			// sides regardless of the order the diff emitted them in.
			var dels, ins []string
			for i < h.dispEnd && len(lines[i]) > 0 && (lines[i][0] == '-' || lines[i][0] == '+') && !isDiffMetaLine(lines[i]) {
				if lines[i][0] == '-' {
					dels = append(dels, lines[i][1:])
				} else {
					ins = append(ins, lines[i][1:])
				}
				i++
			}
			paired := min(len(dels), len(ins))
			for k := 0; k < paired; k++ {
				c.review.rows = append(c.review.rows, diffRow{kind: 'x', left: dels[k], right: ins[k]})
			}
			for k := paired; k < len(dels); k++ {
				c.review.rows = append(c.review.rows, diffRow{kind: '-', left: dels[k]})
			}
			for k := paired; k < len(ins); k++ {
				c.review.rows = append(c.review.rows, diffRow{kind: '+', right: ins[k]})
			}
		}
		h.sideEnd = len(c.review.rows)
	}
	c.review.selected = 0
	c.review.top = max(c.review.hunks[0].dispStart-2, 0)
	c.diffStatus()
}

// diffStatus refreshes the status line with the current hunk and view mode.
func (c *Core) diffStatus() {
	mode := "unified"
	if c.review.side {
		mode = "side-by-side"
	}
	if len(c.review.hunks) == 0 {
		c.review.status = " DIFF " + c.review.title
		return
	}
	c.review.status = fmt.Sprintf(" DIFF %s  hunk %d/%d  %s",
		c.review.title, c.review.selected+1, len(c.review.hunks), mode)
}

// diffViewKey handles keys while the general diff view is open. It never
// changes the document and always returns ReviewNone.
func (c *Core) diffViewKey(key string) ReviewDecision {
	if c.review.hunkPrefix != 0 {
		c.review.hunkPrefix = 0
		if key == "h" || key == "H" || key == "р" || key == "Р" {
			return ReviewNone
		}
	}
	if c.detachPrefix {
		c.detachPrefix = false
		if key == "d" || key == "D" || key == "в" || key == "В" {
			c.detach = true
		}
		return ReviewNone
	}
	switch key {
	case "<C-q>":
		c.detachPrefix = true
	case "q", "Q", "й", "Й", "<Esc>":
		c.review = reviewState{}
	case "]", "ъ":
		c.diffHunkNav(1)
		c.review.hunkPrefix = ']'
	case "[", "х":
		c.diffHunkNav(-1)
		c.review.hunkPrefix = '['
	case "<Tab>", "v", "V", "м", "М":
		c.review.side = !c.review.side
		if h := c.diffHunkAt(c.review.selected); h != nil {
			start := h.dispStart
			if c.review.side {
				start = h.sideStart
			}
			c.review.top = max(start-2, 0)
		}
		c.diffStatus()
	case "j", "<Down>":
		c.review.top = min(c.review.top+1, max(c.diffLen()-c.reviewTextRows(), 0))
	case "k", "<Up>":
		c.review.top = max(c.review.top-1, 0)
	case "<PgDn>":
		c.review.top = min(c.review.top+c.reviewTextRows(), max(c.diffLen()-c.reviewTextRows(), 0))
	case "<PgUp>":
		c.review.top = max(c.review.top-c.reviewTextRows(), 0)
	}
	return ReviewNone
}

// diffLen returns the number of display rows in the current view mode.
func (c *Core) diffLen() int {
	if c.review.side {
		return len(c.review.rows)
	}
	return len(c.review.lines)
}

// diffHunkNav selects the next or previous hunk and scrolls to it.
func (c *Core) diffHunkNav(delta int) {
	if len(c.review.hunks) == 0 {
		return
	}
	c.review.selected = (c.review.selected + delta + len(c.review.hunks)) % len(c.review.hunks)
	h := &c.review.hunks[c.review.selected]
	start := h.dispStart
	if c.review.side {
		start = h.sideStart
	}
	c.review.top = max(start-2, 0)
	c.diffStatus()
}

// diffHunkAt returns the selected hunk, or nil.
func (c *Core) diffHunkAt(idx int) *changesetHunk {
	if idx < 0 || idx >= len(c.review.hunks) {
		return nil
	}
	return &c.review.hunks[idx]
}

// diffHunkAtRow returns the hunk whose side-by-side range contains row.
func (c *Core) diffHunkAtRow(row int) *changesetHunk {
	hunks := c.review.hunks
	lo, hi := 0, len(hunks)-1
	for lo <= hi {
		mid := lo + (hi-lo)/2
		h := &hunks[mid]
		if row < h.sideStart {
			hi = mid - 1
		} else if row >= h.sideEnd {
			lo = mid + 1
		} else {
			return h
		}
	}
	return nil
}

// diffCommand parses :diff. Two existing files compare directly; otherwise the
// arguments are git refs, and a missing second ref means the worktree.
func (c *Core) diffCommand(arg string) {
	fields := strings.Fields(arg)
	switch len(fields) {
	case 0:
		if c.git.root == "" {
			c.fail("usage: :diff <fileA> <fileB> · :diff [refA] [refB]")
			return
		}
		c.git.req = &GitRequest{Kind: GitDiffRefs, RefA: "HEAD"}
		c.info("diffing worktree against HEAD")
	case 1:
		if c.git.root == "" {
			c.fail("usage: :diff <fileA> <fileB> · :diff [refA] [refB]")
			return
		}
		c.git.req = &GitRequest{Kind: GitDiffRefs, RefA: fields[0]}
		c.info("diffing " + fields[0] + " against the worktree")
	default:
		a, b := c.diffResolve(fields[0]), c.diffResolve(fields[1])
		if c.diffExists(a) && c.diffExists(b) {
			c.git.req = &GitRequest{Kind: GitDiffFiles, Paths: []string{a, b}}
			c.info("comparing " + fields[0] + " and " + fields[1])
			return
		}
		if c.git.root == "" {
			c.fail("usage: :diff <fileA> <fileB> · not a git repository")
			return
		}
		c.git.req = &GitRequest{Kind: GitDiffRefs, RefA: fields[0], RefB: fields[1]}
		c.info("diffing " + fields[0] + " → " + fields[1])
	}
}

// diffThisCommand compares the active buffer with the file on disk. The
// buffer is only read, never changed, so an external-edit conflict stays
// resolvable (:diffthis shows both sides at once).
func (c *Core) diffThisCommand() {
	if c.doc.Path == "" {
		c.fail("the active buffer has no file: :diffthis")
		return
	}
	if !c.diffExists(c.doc.Path) {
		c.fail(filepath.Base(c.doc.Path) + " is not on disk")
		return
	}
	text, _ := c.BufferText()
	c.git.req = &GitRequest{Kind: GitDiffBuffer, Path: c.doc.Path, OldText: text}
	c.info("comparing " + filepath.Base(c.doc.Path) + " with disk")
}

// diffResolve resolves a :diff file argument against the project root.
func (c *Core) diffResolve(p string) string {
	if filepath.IsAbs(p) {
		return filepath.Clean(p)
	}
	if c.project.root != "" {
		return filepath.Join(c.project.root, p)
	}
	if wd, err := os.Getwd(); err == nil {
		return filepath.Join(wd, p)
	}
	return p
}

// diffExists reports whether p is an existing regular file.
func (c *Core) diffExists(p string) bool {
	info, err := os.Stat(p)
	return err == nil && !info.IsDir()
}

// renderDiffRows draws the side-by-side view of the general diff inside the
// editor area. Like the unified review it does not allocate in steady state.
func (c *Core) renderDiffRows(g *ui.Grid, y0, rows int) {
	th := &c.theme
	half := max((g.W-1)/2, 1)
	sepStyle := ui.Style{Fg: ui.Palette(238)}
	fileStyle := ui.Style{Fg: ui.Palette(244)}
	sel := c.diffHunkAt(c.review.selected)
	for y := 0; y < rows && c.review.top+y < len(c.review.rows); y++ {
		idx := c.review.top + y
		row := c.review.rows[idx]
		yy := y0 + y
		if row.kind == 'f' {
			g.Text(0, yy, g.W, row.left, fileStyle)
			continue
		}
		st := th.Text
		if h := c.diffHunkAtRow(idx); h != nil && h == sel {
			st.Bg = ui.Palette(238)
			if idx == h.sideStart {
				st.Attr |= ui.Bold
				st.Bg = ui.Palette(236)
			}
		}
		switch row.kind {
		case '@':
			g.Text(0, yy, half, row.left, ui.Style{Fg: ui.Palette(4), Attr: st.Attr, Bg: st.Bg})
		case '-':
			g.Text(0, yy, half, row.left, ui.Style{Fg: ui.Palette(1), Bg: st.Bg})
		case '+':
			g.Text(half+1, yy, g.W-half-1, row.right, ui.Style{Fg: ui.Palette(2), Bg: st.Bg})
		case 'x':
			g.Text(0, yy, half, row.left, ui.Style{Fg: ui.Palette(1), Bg: st.Bg})
			g.Text(half+1, yy, g.W-half-1, row.right, ui.Style{Fg: ui.Palette(2), Bg: st.Bg})
		default:
			g.Text(0, yy, half, row.left, st)
			g.Text(half+1, yy, g.W-half-1, row.right, st)
		}
		if row.kind != '@' {
			g.Text(half, yy, 1, "│", sepStyle)
		}
	}
}

func isDiffMetaLine(line string) bool {
	switch {
	case strings.HasPrefix(line, "diff --git "),
		strings.HasPrefix(line, "index "),
		strings.HasPrefix(line, "--- "),
		strings.HasPrefix(line, "+++ "),
		strings.HasPrefix(line, "new file mode "),
		strings.HasPrefix(line, "deleted file mode "),
		strings.HasPrefix(line, "old mode "),
		strings.HasPrefix(line, "new mode "),
		strings.HasPrefix(line, "similarity index "),
		strings.HasPrefix(line, "rename from "),
		strings.HasPrefix(line, "rename to "),
		strings.HasPrefix(line, "Binary files "):
		return true
	}
	return false
}
