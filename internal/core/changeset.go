package core

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// agentChange is one file's pending changeset for one agent: current buffer
// text compared with the text it had before the agent started editing.
type agentChange struct {
	agent       string
	path        string
	baseline    string
	baseVersion uint64
	version     uint64
	created     bool // newly created file; declining all removes it from disk
	sessionAuto bool // PTY agent supports session-scoped auto-accept from diff
}

type changesetState struct {
	files map[string]map[string]*agentChange // agent -> path -> change
	rev   uint64                             // bumped whenever files changes

	// Cached per-line marks for the active document, rebuilt when the
	// document, its buffer or the changeset changes.
	marks        []agentMark
	marksPath    string
	marksVersion uint64
	marksRev     uint64
}

// agentMark is one line's agent-diff state against the changeset baseline.
type agentMark uint8

const (
	agentMarkNone agentMark = iota
	agentMarkAdded
	agentMarkModified
	agentMarkDeleted
)

// bumpChangeset invalidates the cached gutter marks after the changeset map or
// a review baseline changed.
func (c *Core) bumpChangeset() { c.changeset.rev++ }

// NoteAgentEdit records (or refreshes) the changeset entry after an agent edit
// in propose mode. baseline and baseVersion describe the text before the
// agent's first edit; version is the buffer version after this edit.
func (c *Core) NoteAgentEdit(agentName, path, baseline string, baseVersion, version uint64) {
	if agentName == "" || path == "" {
		return
	}
	if c.changeset.files == nil {
		c.changeset.files = make(map[string]map[string]*agentChange)
	}
	files := c.changeset.files[agentName]
	if files == nil {
		files = make(map[string]*agentChange)
		c.changeset.files[agentName] = files
	}
	if ch := files[path]; ch != nil {
		ch.version = version
		c.bumpChangeset()
		if c.review.kind == reviewChangeset && c.review.agent == agentName && c.review.path == path {
			c.review.version = version
			_ = c.rebuildChangesetReview(c.currentText())
		}
		return
	}
	files[path] = &agentChange{agent: agentName, path: path, baseline: baseline, baseVersion: baseVersion, version: version}
	c.bumpChangeset()
}

// MarkAgentCreated marks a pending changeset entry as a newly created file so
// declining all hunks removes it from disk instead of leaving an empty file.
func (c *Core) MarkAgentCreated(agentName, path string) {
	if ch := c.changeset.files[agentName][path]; ch != nil {
		ch.created = true
	}
}

// MarkAgentSessionAuto marks a pending changeset entry as belonging to a
// running PTY agent whose diff review can switch to session-scoped auto-accept.
func (c *Core) MarkAgentSessionAuto(agentName, path string) {
	if ch := c.changeset.files[agentName][path]; ch != nil {
		ch.sessionAuto = true
	}
	if c.review.kind == reviewChangeset && c.review.agent == agentName && c.review.path == path && !c.review.sessionAuto {
		c.review.sessionAuto = true
		c.review.options = changesetReviewOptions(true)
	}
}

// clearAgentSessionAuto disables the session auto-accept option once a PTY
// agent has exited or been closed.
func (c *Core) clearAgentSessionAuto(agentName string) {
	for _, ch := range c.changeset.files[agentName] {
		ch.sessionAuto = false
	}
	if c.review.kind == reviewChangeset && c.review.agent == agentName && c.review.sessionAuto {
		c.review.sessionAuto = false
		c.review.options = changesetReviewOptions(false)
	}
}

func changesetReviewOptions(sessionAuto bool) []string {
	if sessionAuto {
		return changesetAutoHintOptions
	}
	return changesetReviewHintOptions
}

// ChangesetAgent returns the first agent with pending changes.
func (c *Core) ChangesetAgent() string {
	for agentName := range c.changeset.files {
		return agentName
	}
	return ""
}

// ChangesetSummary lists agent → files with pending proposed changes.
func (c *Core) ChangesetSummary() map[string][]string {
	out := make(map[string][]string, len(c.changeset.files))
	for agentName, files := range c.changeset.files {
		for path := range files {
			out[agentName] = append(out[agentName], path)
		}
	}
	return out
}

// ChangesetPending reports whether agentName has unreviewed edits.
func (c *Core) ChangesetPending(agentName string) bool {
	return len(c.changeset.files[agentName]) > 0
}

// AcceptAgentChanges resolves every pending diff from agentName without
// changing the current buffer text and closes that agent's active review.
func (c *Core) AcceptAgentChanges(agentName string) int {
	files := c.changeset.files[agentName]
	accepted := len(files)
	if accepted == 0 {
		return 0
	}
	delete(c.changeset.files, agentName)
	c.bumpChangeset()
	if c.review.kind == reviewChangeset && c.review.agent == agentName {
		c.review = reviewState{}
	}
	if c.palette.kind == paletteAgentChanges {
		c.palette = paletteState{}
	}
	return accepted
}

// changesetForPath returns the first pending change for path across all
// agents, or nil.
func (c *Core) changesetForPath(path string) *agentChange {
	for _, files := range c.changeset.files {
		if ch := files[path]; ch != nil {
			return ch
		}
	}
	return nil
}

// agentSigns reports whether the active document has a pending changeset, so
// the gutter reserves a column for agent-diff marks.
func (c *Core) agentSigns() bool {
	return c.changesetForPath(c.doc.Path) != nil
}

// rebuildAgentMarks computes the active document's per-line agent-diff marks
// when the document, its buffer or the changeset changed. It is the agent-diff
// counterpart of buildGitMarks and runs only on those changes, not per frame.
func (c *Core) rebuildAgentMarks() {
	path, version := c.doc.Path, c.doc.buf.Version()
	if c.changeset.marksPath == path && c.changeset.marksVersion == version && c.changeset.marksRev == c.changeset.rev {
		return
	}
	c.changeset.marksPath, c.changeset.marksVersion, c.changeset.marksRev = path, version, c.changeset.rev
	ch := c.changesetForPath(path)
	if ch == nil {
		c.changeset.marks = c.changeset.marks[:0]
		return
	}
	_, current, err := c.BufferTextPath(path)
	if err != nil {
		c.changeset.marks = c.changeset.marks[:0]
		return
	}
	c.changeset.marks = buildAgentMarks(ch.baseline, current)
}

// agentMarkAt returns the agent-diff mark for a zero-based line of the active
// document.
func (c *Core) agentMarkAt(line int) agentMark {
	if c.changeset.marksPath != c.doc.Path || line < 0 || line >= len(c.changeset.marks) {
		return agentMarkNone
	}
	return c.changeset.marks[line]
}

// buildAgentMarks maps a line diff from the changeset baseline to the current
// text into one agentMark per current line, following git's gutter convention:
// a replacement shows as modified on its first new line, extra additions as
// added, and a pure deletion on the line that follows it.
func buildAgentMarks(oldText, newText string) []agentMark {
	ops := lineDiff(oldText, newText)
	newLines := 0
	for _, op := range ops {
		if op.kind != '-' {
			newLines++
		}
	}
	marks := make([]agentMark, newLines)
	for _, h := range hunkRanges(ops) {
		oldCount := h.oldEnd - h.oldStart
		newCount := h.newEnd - h.newStart
		if newCount == 0 {
			// Pure deletion: mark the line after the removed block.
			idx := h.newStart
			if idx >= len(marks) {
				idx = len(marks) - 1
			}
			if idx >= 0 && idx < len(marks) {
				if marks[idx] == agentMarkAdded {
					marks[idx] = agentMarkModified
				} else {
					marks[idx] = agentMarkDeleted
				}
			}
			continue
		}
		if h.newStart >= 0 && h.newStart < len(marks) {
			if oldCount > 0 {
				marks[h.newStart] = agentMarkModified
			} else {
				marks[h.newStart] = agentMarkAdded
			}
		}
		for nl := h.newStart + 1; nl < h.newEnd && nl < len(marks); nl++ {
			marks[nl] = agentMarkAdded
		}
	}
	return marks
}

// OpenChangeset opens the review diff of one agent's changes. An empty agent
// picks the first pending changeset. It returns the selected file.
func (c *Core) OpenChangeset(agentName string) (string, error) {
	if agentName == "" {
		agentName = c.ChangesetAgent()
	}
	files := c.changeset.files[agentName]
	if len(files) == 0 {
		return "", fmt.Errorf("no proposed changes from %q", agentName)
	}
	var path string
	for p := range files {
		path = p
		break
	}
	if err := c.openChangesetFile(agentName, path); err != nil {
		return "", err
	}
	return path, nil
}

// openChangesetList opens the review of pending changes. A single file opens
// directly; several show a palette listing every agent and file so the user
// can pick one.
func (c *Core) openChangesetList(agentName string) error {
	type entry struct{ agent, path string }
	var entries []entry
	agents := make([]string, 0, len(c.changeset.files))
	for a := range c.changeset.files {
		agents = append(agents, a)
	}
	sort.Strings(agents)
	for _, a := range agents {
		if agentName != "" && agentName != a {
			continue
		}
		paths := make([]string, 0, len(c.changeset.files[a]))
		for p := range c.changeset.files[a] {
			paths = append(paths, p)
		}
		sort.Strings(paths)
		for _, p := range paths {
			entries = append(entries, entry{agent: a, path: p})
		}
	}
	if len(entries) == 0 {
		if agentName == "" {
			return fmt.Errorf("no proposed changes")
		}
		return fmt.Errorf("no proposed changes from %q", agentName)
	}
	if len(entries) == 1 {
		return c.openChangesetFile(entries[0].agent, entries[0].path)
	}
	c.palette = paletteState{kind: paletteAgentChanges, title: " Agent changes ", width: 72}
	c.palette.all = c.palette.all[:0]
	for _, e := range entries {
		c.palette.all = append(c.palette.all, paletteItem{
			label:   e.path,
			detail:  e.agent,
			path:    e.path,
			command: e.agent,
		})
	}
	c.palette.items = append(c.palette.items[:0], c.palette.all...)
	return nil
}

func (c *Core) openChangesetFile(agentName, path string) error {
	ch := c.changeset.files[agentName][path]
	if ch == nil {
		return fmt.Errorf("no proposed changes for %s from %q", path, agentName)
	}
	_, current, err := c.BufferTextPath(path)
	if err != nil {
		return err
	}
	c.review = reviewState{
		kind:        reviewChangeset,
		agent:       agentName,
		path:        path,
		base:        ch.baseline,
		version:     c.versionOf(path),
		sessionAuto: ch.sessionAuto,
	}
	c.review.title = filepath.Base(path)
	if err := c.rebuildChangesetReview(current); err != nil {
		return err
	}
	if len(c.review.hunks) > 0 {
		c.review.selected = 0
		c.review.top = max(c.review.hunks[0].dispStart-2, 0)
	}
	return nil
}

func (c *Core) versionOf(path string) uint64 {
	b, _, err := c.BufferTextPath(path)
	if err != nil {
		return 0
	}
	return b.Version
}

// rebuildChangesetReview diffs baseline against current and rebuilds the
// display. When they become equal the changeset is resolved and the review
// closes.
func (c *Core) rebuildChangesetReview(current string) error {
	c.bumpChangeset()
	ops := lineDiff(c.review.base, current)
	hunks := hunkRanges(ops)
	c.review.hunks = hunks
	c.review.lines = c.review.lines[:0]
	c.review.lines = append(c.review.lines, fmt.Sprintf("@@ %s  %s -> current @@", c.review.agent, filepath.Base(c.review.path)))
	if len(hunks) == 0 {
		delete(c.changeset.files[c.review.agent], c.review.path)
		if len(c.changeset.files[c.review.agent]) == 0 {
			delete(c.changeset.files, c.review.agent)
		}
		c.changesetResolvedAgent, c.changesetResolvedPath = c.review.agent, c.review.path
		c.review = reviewState{}
		return nil
	}
	hunkAt := make(map[int]int, len(hunks))
	for i, h := range hunks {
		hunkAt[h.opStart] = i
	}
	currentHunk := -1
	for i, op := range ops {
		if idx, ok := hunkAt[i]; ok {
			if currentHunk >= 0 {
				c.review.hunks[currentHunk].dispEnd = len(c.review.lines)
			}
			currentHunk = idx
			h := &c.review.hunks[idx]
			h.dispStart = len(c.review.lines)
			c.review.lines = append(c.review.lines, fmt.Sprintf("@@ hunk %d/%d @@", idx+1, len(hunks)))
		}
		c.review.lines = append(c.review.lines, string(op.kind)+op.line)
	}
	if currentHunk >= 0 {
		c.review.hunks[currentHunk].dispEnd = len(c.review.lines)
	}
	if c.review.selected >= len(hunks) {
		c.review.selected = len(hunks) - 1
	}
	if c.review.selected < 0 {
		c.review.selected = 0
	}
	c.review.status = fmt.Sprintf(" REVIEW %s  hunk %d/%d",
		c.review.title, c.review.selected+1, len(hunks))
	c.review.options = changesetReviewOptions(c.review.sessionAuto)
	return nil
}

// changesetKey handles keys while a changeset review is open.
func (c *Core) changesetKey(key string) ReviewDecision {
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
		return ReviewNone
	case "q", "Q", "й", "Й", "<Esc>":
		c.review = reviewState{}
		return ReviewNone
	case "]", "ъ":
		c.selectHunk(1)
		return ReviewNone
	case "[", "х":
		c.selectHunk(-1)
		return ReviewNone
	case "j", "<Down>":
		c.review.top = min(c.review.top+1, max(len(c.review.lines)-c.reviewTextRows(), 0))
		return ReviewNone
	case "k", "<Up>":
		c.review.top = max(c.review.top-1, 0)
		return ReviewNone
	case "<PgDn>":
		c.review.top = min(c.review.top+c.reviewTextRows(), max(len(c.review.lines)-c.reviewTextRows(), 0))
		return ReviewNone
	case "<PgUp>":
		c.review.top = max(c.review.top-c.reviewTextRows(), 0)
		return ReviewNone
	case "<C-s>":
		if _, _, err := c.SaveBufferPath(c.review.path); err != nil {
			c.review.status = " ERROR " + err.Error()
		} else {
			c.review.status = " REVIEW " + c.review.title + " saved"
		}
		c.review.options = changesetReviewOptions(c.review.sessionAuto)
		return ReviewNone
	case "a", "A", "ф", "Ф":
		if c.review.sessionAuto {
			c.autoAcceptSessionChangeset()
		}
		return ReviewNone
	case "y", "Y", "н", "Н":
		if key == "Y" || key == "Н" {
			c.acceptAllHunks()
		} else {
			c.acceptChangesetHunk()
		}
		return ReviewNone
	case "n", "N", "т", "Т":
		if key == "N" || key == "Т" {
			c.declineAllHunks()
		} else {
			c.revertChangesetHunk()
		}
		return ReviewNone
	}
	return ReviewNone
}

func (c *Core) selectHunk(delta int) {
	if len(c.review.hunks) == 0 {
		return
	}
	c.review.selected = (c.review.selected + delta + len(c.review.hunks)) % len(c.review.hunks)
	h := c.review.hunks[c.review.selected]
	c.review.top = max(h.dispStart-2, 0)
	c.review.status = fmt.Sprintf(" REVIEW %s  hunk %d/%d",
		c.review.title, c.review.selected+1, len(c.review.hunks))
}

func (c *Core) autoAcceptSessionChangeset() {
	agentName, path := c.review.agent, c.review.path
	if agentName == "" {
		return
	}
	c.AcceptAgentChanges(agentName)
	c.changesetResolvedAgent, c.changesetResolvedPath = agentName, path
	c.reviewAutoAgent = agentName
}

func (c *Core) currentText() string {
	_, text, err := c.BufferTextPath(c.review.path)
	if err != nil {
		return ""
	}
	return text
}

func (c *Core) acceptChangesetHunk() {
	if len(c.review.hunks) == 0 {
		return
	}
	h := c.review.hunks[c.review.selected]
	baseLines, trailing := splitTextLines(c.review.base)
	curLines, curTrailing := splitTextLines(c.currentText())
	if len(baseLines) == 0 {
		trailing = curTrailing
	}
	if h.oldStart > len(baseLines) || h.newStart > len(curLines) || h.oldEnd > len(baseLines) || h.newEnd > len(curLines) {
		c.review.status = " ERROR the changes moved; close the review and open it again"
		return
	}
	merged := make([]string, 0, len(baseLines)+h.newEnd-h.newStart)
	merged = append(merged, baseLines[:h.oldStart]...)
	merged = append(merged, curLines[h.newStart:h.newEnd]...)
	merged = append(merged, baseLines[h.oldEnd:]...)
	c.review.base = joinTextLines(merged, trailing)
	if ch := c.changeset.files[c.review.agent][c.review.path]; ch != nil {
		ch.baseline = c.review.base
	}
	if err := c.rebuildChangesetReview(c.currentText()); err != nil {
		c.review.status = " ERROR " + err.Error()
	}
}

func (c *Core) acceptAllHunks() {
	ch := c.changeset.files[c.review.agent][c.review.path]
	if ch == nil {
		c.review = reviewState{}
		return
	}
	ch.baseline = c.currentText()
	c.review.base = ch.baseline
	c.rebuildChangesetReview(ch.baseline)
}

func (c *Core) revertChangesetHunk() {
	if len(c.review.hunks) == 0 {
		return
	}
	h := c.review.hunks[c.review.selected]
	baseLines, _ := splitTextLines(c.review.base)
	curLines, curTrailing := splitTextLines(c.currentText())
	if h.oldStart > len(baseLines) || h.newStart > len(curLines) || h.oldEnd > len(baseLines) || h.newEnd > len(curLines) {
		c.review.status = " ERROR the changes moved; close the review and open it again"
		return
	}
	merged := make([]string, 0, len(curLines)+h.oldEnd-h.oldStart)
	merged = append(merged, curLines[:h.newStart]...)
	merged = append(merged, baseLines[h.oldStart:h.oldEnd]...)
	merged = append(merged, curLines[h.newEnd:]...)
	text := joinTextLines(merged, curTrailing)
	if err := c.replaceFile(c.review.path, c.review.version, text); err != nil {
		c.review.status = " ERROR " + err.Error()
		return
	}
	c.review.version = c.versionOf(c.review.path)
	if ch := c.changeset.files[c.review.agent][c.review.path]; ch != nil {
		ch.version = c.review.version
	}
	if err := c.rebuildChangesetReview(text); err != nil {
		c.review.status = " ERROR " + err.Error()
	}
}

func (c *Core) revertAllHunks() {
	ch := c.changeset.files[c.review.agent][c.review.path]
	if ch == nil {
		c.review = reviewState{}
		return
	}
	if err := c.replaceFile(c.review.path, c.review.version, ch.baseline); err != nil {
		c.review.status = " ERROR " + err.Error()
		return
	}
	c.review.version = c.versionOf(c.review.path)
	c.rebuildChangesetReview(ch.baseline)
}

func (c *Core) declineAllHunks() {
	agentName, path := c.review.agent, c.review.path
	if ch := c.changeset.files[agentName][path]; ch != nil && ch.created {
		delete(c.changeset.files[agentName], path)
		if len(c.changeset.files[agentName]) == 0 {
			delete(c.changeset.files, agentName)
		}
		c.bumpChangeset()
		c.changesetResolvedAgent, c.changesetResolvedPath = agentName, path
		c.review = reviewState{}
		if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			c.fail("remove declined file: " + err.Error())
			return
		}
		c.CloseTabByPath(path)
		c.requestGitRefresh()
		return
	}
	c.revertAllHunks()
	if c.review.kind == reviewNone {
		if _, _, err := c.SaveBufferPath(path); err != nil {
			c.fail("save declined changes: " + err.Error())
		}
	}
}

func (c *Core) replaceFile(path string, version uint64, text string) error {
	b, current, err := c.BufferTextPath(path)
	if err != nil {
		return err
	}
	if b.Version != version {
		return fmt.Errorf("the buffer changed while the review was open; q closes it")
	}
	_, err = c.EditAtPath(path, version, 0, len(current), text, AuthorUser)
	return err
}

// TakeChangesetResolved reports that the last review finished and the
// changeset was fully accepted or reverted.
func (c *Core) TakeChangesetResolved() (agentName, path string, ok bool) {
	agentName, path = c.changesetResolvedAgent, c.changesetResolvedPath
	c.changesetResolvedAgent, c.changesetResolvedPath = "", ""
	return agentName, path, agentName != ""
}

// TakeReviewAutoAgent reports that the user chose session-scoped auto-accept
// from a PTY diff review and returns that agent's ID.
func (c *Core) TakeReviewAutoAgent() (string, bool) {
	id := c.reviewAutoAgent
	c.reviewAutoAgent = ""
	return id, id != ""
}

func splitTextLines(text string) ([]string, bool) {
	if text == "" {
		return nil, false
	}
	trailing := strings.HasSuffix(text, "\n")
	lines := strings.Split(text, "\n")
	if trailing {
		lines = lines[:len(lines)-1]
	}
	return lines, trailing
}

func joinTextLines(lines []string, trailing bool) string {
	text := strings.Join(lines, "\n")
	if trailing {
		text += "\n"
	}
	return text
}

// diffOp is one line of a line diff: ' ' common, '+' only in the new text,
// '-' only in the old text.
type diffOp struct {
	kind byte
	line string
}

// lineDiff returns a line diff from oldText to newText.
func lineDiff(oldText, newText string) []diffOp {
	oldLines, _ := splitTextLines(oldText)
	newLines, _ := splitTextLines(newText)
	if len(oldLines)*len(newLines) > 1_000_000 {
		out := make([]diffOp, 0, len(oldLines)+len(newLines))
		for _, line := range oldLines {
			out = append(out, diffOp{'-', line})
		}
		for _, line := range newLines {
			out = append(out, diffOp{'+', line})
		}
		return out
	}
	width := len(newLines) + 1
	lcs := make([]int, (len(oldLines)+1)*width)
	for i := len(oldLines) - 1; i >= 0; i-- {
		for j := len(newLines) - 1; j >= 0; j-- {
			if oldLines[i] == newLines[j] {
				lcs[i*width+j] = lcs[(i+1)*width+j+1] + 1
			} else {
				lcs[i*width+j] = max(lcs[(i+1)*width+j], lcs[i*width+j+1])
			}
		}
	}
	out := make([]diffOp, 0, max(len(oldLines), len(newLines)))
	for i, j := 0, 0; i < len(oldLines) || j < len(newLines); {
		switch {
		case i < len(oldLines) && j < len(newLines) && oldLines[i] == newLines[j]:
			out = append(out, diffOp{' ', oldLines[i]})
			i++
			j++
		case j < len(newLines) && (i == len(oldLines) || lcs[i*width+j+1] >= lcs[(i+1)*width+j]):
			out = append(out, diffOp{'+', newLines[j]})
			j++
		default:
			out = append(out, diffOp{'-', oldLines[i]})
			i++
		}
	}
	return out
}

// changesetHunk groups adjacent changed lines. oldStart/oldEnd index the
// baseline lines; newStart/newEnd index the current lines; dispStart/dispEnd
// index the review display; sideStart/sideEnd index the side-by-side display
// rows (only set by the general diff view).
type changesetHunk struct {
	opStart            int
	oldStart, oldEnd   int
	newStart, newEnd   int
	dispStart, dispEnd int
	sideStart, sideEnd int
}

// hunkRanges groups adjacent changed lines.
func hunkRanges(ops []diffOp) []changesetHunk {
	var hunks []changesetHunk
	oldLine, newLine := 0, 0
	for i := 0; i < len(ops); {
		if ops[i].kind == ' ' {
			oldLine++
			newLine++
			i++
			continue
		}
		h := changesetHunk{opStart: i, oldStart: oldLine, newStart: newLine}
		for i < len(ops) && ops[i].kind != ' ' {
			if ops[i].kind == '-' {
				oldLine++
			} else {
				newLine++
			}
			i++
		}
		h.oldEnd, h.newEnd = oldLine, newLine
		hunks = append(hunks, h)
	}
	return hunks
}
