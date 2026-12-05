package core

import (
	"errors"
	"fmt"
	"strings"

	"github.com/DmitriiTrifonov/ezh/internal/merge"
	"github.com/DmitriiTrifonov/ezh/internal/ui"
)

const (
	mergePaneOurs = iota
	mergePaneResult
	mergePaneTheirs
)

type mergeState struct {
	active   bool
	doc      *merge.Document
	choices  []merge.Choice
	selected int
	ours     merge.View
	theirs   merge.View
	result   merge.View
	top      [3]int
	version  uint64
	path     string
	title    string
	headers  [3]string
	status   string
	err      string
}

// openMerge shows the 3-way view for the conflict markers in the active
// buffer. The buffer itself is untouched until every conflict has a choice
// and the user applies the result.
func (c *Core) openMerge() error {
	if c.git.root == "" {
		c.fail("not a git repository")
		return errors.New("not a git repository")
	}
	if c.doc.Path == "" {
		c.fail("merge needs a file on disk")
		return errors.New("merge needs a file on disk")
	}
	doc, err := merge.Parse(c.text().String())
	if err != nil {
		c.fail("merge: " + err.Error())
		return fmt.Errorf("merge: %w", err)
	}
	if len(doc.Conflicts) == 0 {
		c.fail("no conflict markers in " + c.doc.short())
		return fmt.Errorf("no conflict markers in %s", c.doc.short())
	}
	c.merge = mergeState{
		active:  true,
		doc:     doc,
		choices: make([]merge.Choice, len(doc.Conflicts)),
		version: c.doc.buf.Version(),
		path:    c.doc.Path,
		title:   " Merge · " + c.doc.short() + " ",
	}
	c.merge.selected = c.merge.firstUnresolved()
	c.mergeRebuild()
	c.mergeScrollToSelected()
	c.info(fmt.Sprintf("merge: %d conflicts; o ours, t theirs, b both", len(doc.Conflicts)))
	return nil
}

// OpenMerge selects path (when it is not empty) and opens the 3-way view for
// its conflict markers. It is the Core API entry point behind `ezh
// mergetool`; without a path it works on the active buffer, like :git merge.
func (c *Core) OpenMerge(path string) error {
	if path != "" {
		if err := c.RevealPath(path, 1, 1); err != nil {
			c.fail("merge: " + err.Error())
			return fmt.Errorf("merge: %w", err)
		}
	}
	return c.openMerge()
}

func (m *mergeState) firstUnresolved() int {
	for i, choice := range m.choices {
		if choice == merge.Unresolved {
			return i
		}
	}
	return max(len(m.choices)-1, 0)
}

func (m *mergeState) nextUnresolved(from int) int {
	n := len(m.choices)
	if n == 0 {
		return -1
	}
	for step := 1; step <= n; step++ {
		i := (from + step) % n
		if m.choices[i] == merge.Unresolved {
			return i
		}
	}
	return -1
}

func (m *mergeState) unresolved() int {
	n := 0
	for _, choice := range m.choices {
		if choice == merge.Unresolved {
			n++
		}
	}
	return n
}

func (c *Core) mergeRebuild() {
	m := &c.merge
	m.ours = m.doc.Ours()
	m.theirs = m.doc.Theirs()
	m.result = m.doc.Result(m.choices)
	m.headers[mergePaneOurs] = " OURS "
	m.headers[mergePaneResult] = " RESULT "
	m.headers[mergePaneTheirs] = " THEIRS "
	if m.selected >= 0 && m.selected < len(m.doc.Conflicts) {
		conflict := &m.doc.Conflicts[m.selected]
		if conflict.OursLabel != "" {
			m.headers[mergePaneOurs] = " OURS · " + conflict.OursLabel + " "
		}
		if conflict.TheirsLabel != "" {
			m.headers[mergePaneTheirs] = " THEIRS · " + conflict.TheirsLabel + " "
		}
	}
	m.status = c.mergeStatusText()
}

func (c *Core) mergeStatusText() string {
	m := &c.merge
	if m.err != "" {
		return " " + m.err + " · Esc closes "
	}
	total := len(m.choices)
	if total == 0 {
		return " "
	}
	if m.unresolved() == 0 {
		return fmt.Sprintf(" Merge · all %d conflicts resolved · Ctrl-s applies, saves and stages · Esc cancels ", total)
	}
	return fmt.Sprintf(" Merge · %d/%d unresolved · conflict %d/%d · o ours · t theirs · b both · u undo · n/p move · Ctrl-s apply ",
		m.unresolved(), total, m.selected+1, total)
}

func (c *Core) mergeRows() int { return max(c.h-3, 1) }

func (c *Core) mergeScrollToSelected() {
	m := &c.merge
	if m.selected < 0 || m.selected >= len(m.choices) {
		return
	}
	rows := c.mergeRows()
	set := func(pane int, view merge.View) {
		top := 0
		if m.selected < len(view.Ranges) {
			top = view.Ranges[m.selected].Start - rows/3
		}
		m.top[pane] = min(max(top, 0), max(len(view.Lines)-rows, 0))
	}
	set(mergePaneOurs, m.ours)
	set(mergePaneResult, m.result)
	set(mergePaneTheirs, m.theirs)
}

func (c *Core) mergeScroll(delta int) {
	m := &c.merge
	rows := c.mergeRows()
	limit := [3]int{len(m.ours.Lines), len(m.result.Lines), len(m.theirs.Lines)}
	for pane := range m.top {
		m.top[pane] = min(max(m.top[pane]+delta, 0), max(limit[pane]-rows, 0))
	}
}

func (c *Core) mergeStep(delta int) {
	m := &c.merge
	n := len(m.choices)
	if n == 0 {
		return
	}
	m.selected = (m.selected + delta + n) % n
	m.err = ""
	c.mergeRebuild()
	c.mergeScrollToSelected()
}

func (c *Core) mergeChoose(choice merge.Choice) {
	m := &c.merge
	if m.selected < 0 || m.selected >= len(m.choices) {
		return
	}
	m.choices[m.selected] = choice
	m.err = ""
	if next := m.nextUnresolved(m.selected); next >= 0 {
		m.selected = next
	}
	c.mergeRebuild()
	c.mergeScrollToSelected()
}

func (c *Core) mergeUndo() {
	m := &c.merge
	if m.selected < 0 || m.selected >= len(m.choices) {
		return
	}
	m.choices[m.selected] = merge.Unresolved
	m.err = ""
	c.mergeRebuild()
	c.mergeScrollToSelected()
}

func (c *Core) mergeApply() {
	m := &c.merge
	if m.unresolved() > 0 {
		m.err = fmt.Sprintf("%d conflict(s) still unresolved", m.unresolved())
		m.status = c.mergeStatusText()
		c.fail("merge: " + m.err)
		return
	}
	if c.doc.Path != m.path {
		m.err = "the active file changed; reopen :git merge"
		m.status = c.mergeStatusText()
		return
	}
	if c.doc.buf.Version() != m.version {
		m.err = "the buffer changed while merging; reopen :git merge"
		m.status = c.mergeStatusText()
		return
	}
	text := m.doc.Text(m.result)
	count := len(m.choices)
	version, err := c.EditAt(m.version, 0, c.doc.buf.Len(), text, AuthorUser)
	if err != nil {
		m.err = err.Error()
		m.status = c.mergeStatusText()
		c.fail("merge: " + err.Error())
		return
	}
	m.version = version
	if _, err := c.SaveBuffer(); err != nil {
		m.err = "save: " + err.Error()
		m.status = c.mergeStatusText()
		c.fail("merge: " + err.Error())
		return
	}
	path := c.doc.Path
	c.merge = mergeState{}
	c.info(fmt.Sprintf("resolved %d conflict(s) in %s; staging", count, c.doc.short()))
	c.git.req = &GitRequest{Kind: GitStageFile, Path: path}
}

func (c *Core) mergeKey(key string) {
	switch key {
	case "<Esc>", "q", "Q", "й", "Й":
		c.merge = mergeState{}
		c.info("merge closed; the buffer keeps its conflict markers")
	case "o", "O", "щ", "Щ":
		c.mergeChoose(merge.Ours)
	case "t", "T", "е", "Е":
		c.mergeChoose(merge.Theirs)
	case "b", "B", "и", "И":
		c.mergeChoose(merge.Both)
	case "u", "U", "г", "Г":
		c.mergeUndo()
	case "n":
		c.mergeStep(1)
	case "p":
		c.mergeStep(-1)
	case "j", "<Down>":
		c.mergeScroll(1)
	case "k", "<Up>":
		c.mergeScroll(-1)
	case "<PgDn>", "<C-d>":
		c.mergeScroll(c.mergeRows())
	case "<PgUp>", "<C-u>":
		c.mergeScroll(-c.mergeRows())
	case "<C-s>", "<C-CR>":
		c.mergeApply()
	}
}

// renderMerge paints ours | result | theirs with the selected conflict
// highlighted in all three panes.
func (c *Core) renderMerge(g *ui.Grid) ui.Cursor {
	th := &c.theme
	m := &c.merge
	g.Fill(0, 0, g.W, g.H, ' ', th.Text)
	g.Fill(0, 0, g.W, 1, ' ', th.ModeNormal)
	g.Text(0, 0, g.W, m.title, th.ModeNormal)
	g.Fill(0, 1, g.W, 1, ' ', th.StatusDim)

	total := max(g.W-2, 0)
	left := total / 3
	middle := total - 2*left
	xOurs := 0
	xResult := xOurs + left + 1
	xTheirs := xResult + middle + 1
	right := max(g.W-xTheirs, 0)

	g.Text(xOurs, 1, xOurs+left, m.headers[mergePaneOurs], th.StatusDim)
	g.Text(xResult, 1, xResult+middle, m.headers[mergePaneResult], th.StatusDim)
	g.Text(xTheirs, 1, xTheirs+right, m.headers[mergePaneTheirs], th.StatusDim)
	for y := 1; y < g.H-1; y++ {
		g.Set(xOurs+left, y, '│', th.StatusDim)
		g.Set(xResult+middle, y, '│', th.StatusDim)
	}

	rows := max(g.H-3, 1)
	c.renderMergePane(g, xOurs, 2, left, rows, &m.ours, mergePaneOurs)
	c.renderMergePane(g, xResult, 2, middle, rows, &m.result, mergePaneResult)
	c.renderMergePane(g, xTheirs, 2, right, rows, &m.theirs, mergePaneTheirs)

	g.Fill(0, g.H-1, g.W, 1, ' ', th.Status)
	st := th.Status
	if m.err != "" {
		st = th.Error
	}
	g.Text(0, g.H-1, g.W, m.status, st)
	return ui.Cursor{Shape: ui.CursorHidden}
}

func (c *Core) renderMergePane(g *ui.Grid, x, y, width, rows int, view *merge.View, pane int) {
	if width <= 0 {
		return
	}
	m := &c.merge
	top := min(max(m.top[pane], 0), max(len(view.Lines)-rows, 0))
	m.top[pane] = top
	var selected merge.Range
	if m.selected >= 0 && m.selected < len(view.Ranges) {
		selected = view.Ranges[m.selected]
	}
	for row := 0; row < rows; row++ {
		line := top + row
		if line >= len(view.Lines) {
			break
		}
		st := c.theme.Text
		switch {
		case line >= selected.Start && line < selected.End:
			st = c.theme.Selection
			st.Attr |= ui.Reverse
		case pane == mergePaneResult && mergeMarkerLine(view.Lines[line]):
			st = c.theme.GitDeleted
		}
		g.Fill(x, y+row, width, 1, ' ', st)
		c.mergeText(g, x, y+row, x+width, view.Lines[line], st)
	}
}

func mergeMarkerLine(line string) bool {
	for _, prefix := range [...]string{"<<<<<<<", "|||||||", "=======", ">>>>>>>"} {
		if strings.HasPrefix(line, prefix) {
			return true
		}
	}
	return false
}

// mergeText paints a line with tab stops, without allocating.
func (c *Core) mergeText(g *ui.Grid, x, y, limit int, s string, st ui.Style) {
	col := 0
	for _, r := range s {
		show, width := ui.Glyph(r, col, c.cfg.TabWidth)
		if x+col+width > limit {
			break
		}
		g.Set(x+col, y, show[0], st)
		for i := 1; i < width; i++ {
			ch := rune(0)
			if i == 1 {
				ch = show[1]
			}
			g.Set(x+col+i, y, ch, st)
		}
		col += width
	}
}
