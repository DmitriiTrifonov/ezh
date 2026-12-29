package core

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/DmitriiTrifonov/ezh/internal/ui"
)

// ReviewDecision is a user's answer to a proposed agent diff.
type ReviewDecision int

const (
	ReviewNone ReviewDecision = iota
	ReviewAccept
	ReviewReject
)

const (
	reviewAcceptLabel    = "[Accept]"
	reviewAutoLabel      = "[Auto session]"
	reviewAutoShortLabel = "[Auto]"
	reviewDeclineLabel   = "[Decline]"
)

var (
	blockingReviewOptions      = []string{"y accept", "n reject", "Ctrl-q d detach"}
	blockingReviewErrorOptions = []string{"n reject"}
	changesetReviewHintOptions = []string{"y accept", "n revert", "]h/[h", "Y accept all", "N decline+save", "Ctrl-s save", "q close"}
	changesetAutoHintOptions   = []string{"y accept", "n revert", "a auto", "]h/[h", "Y accept all", "N decline+save", "Ctrl-s save", "q close"}
)

type reviewKind uint8

const (
	reviewNone reviewKind = iota
	reviewBlocking
	reviewChangeset
	reviewDiff
)

type reviewState struct {
	kind    reviewKind
	id      string
	title   string
	status  string
	options []string
	lines   []string
	top     int
	err     string

	// Changeset review (reviewChangeset).
	agent       string
	path        string
	base        string
	version     uint64
	hunks       []changesetHunk
	selected    int
	sessionAuto bool // PTY agent supports session-scoped auto-accept from diff

	// General diff view (reviewDiff).
	rows       []diffRow // side-by-side display rows
	side       bool      // side-by-side instead of unified
	hunkPrefix byte      // pending ']' or '[' of a ]h/[h sequence
}

// ShowReview opens a unified diff without changing the document.
func (c *Core) ShowReview(id, title, oldText, newText string) {
	c.review = reviewState{
		kind:    reviewBlocking,
		id:      id,
		title:   title,
		status:  " REVIEW " + title,
		options: blockingReviewOptions,
		lines:   unifiedDiff(oldText, newText),
	}
	c.detachPrefix = false
}

// ActiveReview returns the visible diff ID.
func (c *Core) ActiveReview() (string, bool) {
	if c.review.kind == reviewNone {
		return "", false
	}
	if c.review.kind == reviewChangeset {
		return "changeset:" + c.review.agent, true
	}
	if c.review.kind == reviewDiff {
		return "diff:" + c.review.title, true
	}
	return c.review.id, true
}

// ChangesetReviewActive reports whether the review is an agent changeset.
func (c *Core) ChangesetReviewActive() bool { return c.review.kind == reviewChangeset }

// CloseReview closes the diff without changing the document.
func (c *Core) CloseReview() { c.review = reviewState{}; c.detachPrefix = false }

// SetReviewError keeps the diff open and explains why it could not be accepted.
func (c *Core) SetReviewError(err error) {
	if err == nil {
		c.review.err = ""
		c.review.status = " REVIEW " + c.review.title
		c.review.options = blockingReviewOptions
	} else {
		c.review.err = err.Error()
		c.review.status = " ERROR " + c.review.err
		c.review.options = blockingReviewErrorOptions
	}
}

// AcceptReview applies and saves the proposal as one agent undo group.
func (c *Core) AcceptReview(version uint64, newText string) (int64, error) {
	_, current := c.BufferText()
	if current != version {
		return 0, &reviewStaleError{}
	}
	if c.doc != nil && c.doc.Path != "" {
		if err := os.MkdirAll(filepath.Dir(c.doc.Path), 0o755); err != nil {
			return 0, err
		}
	}
	if _, err := c.EditAt(version, 0, c.doc.buf.Len(), newText, AuthorAgent); err != nil {
		return 0, err
	}
	n, err := c.SaveBuffer()
	if err != nil {
		return 0, err
	}
	c.CloseReview()
	return n, nil
}

// CloseTabByPath force-closes the tab for path when other tabs remain open.
func (c *Core) CloseTabByPath(path string) {
	if len(c.tabs) <= 1 || path == "" {
		return
	}
	clean := filepath.Clean(path)
	for i, t := range c.tabs {
		if t.doc != nil && t.doc.Path != "" && filepath.Clean(t.doc.Path) == clean {
			c.closeTabIndex(i, true)
			return
		}
	}
}

type reviewStaleError struct{}

func (*reviewStaleError) Error() string {
	return "the buffer changed after this diff opened; reject and ask the agent again"
}

// ReviewKey handles scrolling and review answers. Global detach keys return
// ReviewNone, just as they do in a terminal panel. A changeset review is
// handled entirely here and returns ReviewNone.
func (c *Core) ReviewKey(key string) ReviewDecision {
	if c.review.kind == reviewChangeset {
		return c.changesetKey(key)
	}
	if c.review.kind == reviewDiff {
		return c.diffViewKey(key)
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
	case "y", "Y", "н", "Н":
		return ReviewAccept
	case "n", "N", "т", "Т":
		return ReviewReject
	case "j", "<Down>":
		c.review.top = min(c.review.top+1, max(len(c.review.lines)-c.reviewTextRows(), 0))
	case "k", "<Up>":
		c.review.top = max(c.review.top-1, 0)
	case "<PgDn>":
		c.review.top = min(c.review.top+c.reviewTextRows(), max(len(c.review.lines)-c.reviewTextRows(), 0))
	case "<PgUp>":
		c.review.top = max(c.review.top-c.reviewTextRows(), 0)
	}
	return ReviewNone
}

// ReviewMouse handles the review's buttons and scrolling. Declining a
// whole-file changeset also saves the restored text.
func (c *Core) ReviewMouse(m Mouse) ReviewDecision {
	if c.review.kind == reviewNone {
		return ReviewNone
	}
	x, y, width, height := c.editorArea()
	m.X -= x
	m.Y -= y
	switch m.Action {
	case WheelUp:
		return c.ReviewKey("k")
	case WheelDown:
		return c.ReviewKey("j")
	case Press:
	default:
		return ReviewNone
	}
	if c.review.kind == reviewDiff {
		return ReviewNone // the general diff view has no buttons
	}
	if m.Y != height-2 {
		return ReviewNone
	}
	btns := layoutReviewButtons(width, c.reviewHasAuto())
	if m.X >= btns.accept.x && m.X < btns.accept.x+len(btns.accept.label) {
		return c.ReviewKey("Y")
	}
	if btns.auto.label != "" && m.X >= btns.auto.x && m.X < btns.auto.x+len(btns.auto.label) {
		return c.ReviewKey("a")
	}
	if m.X >= btns.decline.x && m.X < btns.decline.x+len(btns.decline.label) {
		return c.ReviewKey("N")
	}
	return ReviewNone
}

type reviewButton struct {
	x     int
	label string
}

type reviewButtons struct {
	accept  reviewButton
	auto    reviewButton
	decline reviewButton
	startX  int
	width   int
}

func (c *Core) reviewHasAuto() bool {
	return c.review.kind == reviewChangeset && c.review.sessionAuto
}

func layoutReviewButtons(width int, showAuto bool) reviewButtons {
	if !showAuto {
		declineX := max(width-len(reviewDeclineLabel), 0)
		acceptX := max(declineX-len(reviewAcceptLabel)-2, 0)
		return reviewButtons{
			accept:  reviewButton{x: acceptX, label: reviewAcceptLabel},
			decline: reviewButton{x: declineX, label: reviewDeclineLabel},
			startX:  acceptX,
			width:   len(reviewAcceptLabel) + 2 + len(reviewDeclineLabel),
		}
	}
	autoLabel := reviewAutoLabel
	fullW := len(reviewAcceptLabel) + 1 + len(reviewAutoLabel) + 1 + len(reviewDeclineLabel)
	if width < fullW {
		autoLabel = reviewAutoShortLabel
	}
	declineX := max(width-len(reviewDeclineLabel), 0)
	autoX := max(declineX-len(autoLabel)-1, 0)
	acceptX := max(autoX-len(reviewAcceptLabel)-1, 0)
	return reviewButtons{
		accept:  reviewButton{x: acceptX, label: reviewAcceptLabel},
		auto:    reviewButton{x: autoX, label: autoLabel},
		decline: reviewButton{x: declineX, label: reviewDeclineLabel},
		startX:  acceptX,
		width:   len(reviewAcceptLabel) + 1 + len(autoLabel) + 1 + len(reviewDeclineLabel),
	}
}

func reviewButtonPositions(width int) (acceptX, declineX int) {
	btns := layoutReviewButtons(width, false)
	return btns.accept.x, btns.decline.x
}

func (c *Core) reviewFooterRows(width, height int) int {
	if height < c.tabRows()+4 {
		return 1
	}
	if c.review.kind == reviewDiff {
		return 1 // the button-free diff footer never wraps
	}
	btnW := layoutReviewButtons(width, c.reviewHasAuto()).width
	textW := ui.TextWidth(c.review.status)
	if len(c.review.options) > 0 {
		if textW > 0 {
			textW += 2
		}
		for i, opt := range c.review.options {
			if i > 0 {
				textW += 3 // " · "
			}
			textW += ui.TextWidth(opt)
		}
	}
	if textW > 0 && textW+2+btnW > width {
		return 2
	}
	return 1
}

func (c *Core) reviewTextRows() int {
	_, _, width, height := c.editorArea()
	return max(height-1-c.reviewFooterRows(width, height)-c.tabRows(), 1)
}

// renderReview draws the active review diff inside the editor area so any
// surrounding tool windows stay visible. It does not allocate in steady state.
func (c *Core) renderReview(g *ui.Grid) ui.Cursor {
	th := &c.theme
	g.Fill(0, 0, g.W, g.H, ' ', th.Text)
	if c.tabRows() != 0 {
		x := g.Text(0, 0, g.W, " REVIEW ", th.ModeNormal)
		x = g.Text(x, 0, g.W, c.review.title, th.ModeNormal)
		g.Text(x, 0, g.W, " ", th.ModeNormal)
	}
	y0 := c.tabRows()
	footerRows := c.reviewFooterRows(g.W, g.H)
	rows := max(g.H-1-footerRows-y0, 1)
	if c.review.kind == reviewDiff && c.review.side {
		c.renderDiffRows(g, y0, rows)
		c.renderReviewFooter(g, footerRows)
		cur := ui.Cursor{Shape: ui.CursorHidden}
		c.renderMessage(g, &cur)
		return cur
	}
	for y := 0; y < rows && c.review.top+y < len(c.review.lines); y++ {
		lineNo := c.review.top + y
		line := c.review.lines[lineNo]
		st := th.Text
		if strings.HasPrefix(line, "+") {
			st.Fg = ui.Palette(2)
		} else if strings.HasPrefix(line, "-") {
			st.Fg = ui.Palette(1)
		} else if strings.HasPrefix(line, "@@") {
			st.Fg = ui.Palette(4)
		}
		if c.review.kind == reviewChangeset || c.review.kind == reviewDiff {
			if h := c.hunkAtLine(lineNo); h != nil {
				if c.review.selected >= 0 && c.review.selected < len(c.review.hunks) && h == &c.review.hunks[c.review.selected] {
					st.Bg = ui.Palette(238)
				}
				if lineNo == h.dispStart {
					st.Attr |= ui.Bold
					st.Bg = ui.Palette(236)
				}
			}
		}
		g.Text(0, y0+y, g.W, line, st)
	}
	c.renderReviewFooter(g, footerRows)
	cur := ui.Cursor{Shape: ui.CursorHidden}
	c.renderMessage(g, &cur)
	return cur
}

func (c *Core) renderReviewFooter(g *ui.Grid, footerRows int) {
	th := &c.theme
	statusRow := g.H - 2
	if statusRow < 0 {
		return
	}
	if c.review.kind == reviewDiff {
		g.Fill(0, statusRow, g.W, 1, ' ', th.Status)
		x := g.Text(0, statusRow, g.W, c.review.status, th.Status)
		for i, opt := range c.review.options {
			sep := " · "
			if i == 0 && x > 0 {
				sep = "  "
			}
			if x >= g.W {
				break
			}
			x = g.Text(x, statusRow, g.W, sep, th.Status)
			x = g.Text(x, statusRow, g.W, opt, th.Status)
		}
		return
	}
	btns := layoutReviewButtons(g.W, c.reviewHasAuto())
	if footerRows == 1 {
		g.Fill(0, statusRow, g.W, 1, ' ', th.Status)
		limit := max(btns.startX-1, 0)
		x := g.Text(0, statusRow, limit, c.review.status, th.Status)
		if len(c.review.options) > 0 {
			if x > 0 {
				x = g.Text(x, statusRow, limit, "  ", th.Status)
			}
			for i, opt := range c.review.options {
				if i > 0 {
					x = g.Text(x, statusRow, limit, " · ", th.Status)
				}
				x = g.Text(x, statusRow, limit, opt, th.Status)
			}
		}
	} else {
		row1, row2 := g.H-3, g.H-2
		g.Fill(0, row1, g.W, 2, ' ', th.Status)
		x := g.Text(0, row1, g.W, c.review.status, th.Status)
		nextOpt := 0
		if ui.TextWidth(c.review.status) < g.W {
			for nextOpt < len(c.review.options) {
				sep := " · "
				if nextOpt == 0 {
					if x > 0 {
						sep = "  "
					} else {
						sep = ""
					}
				}
				need := ui.TextWidth(sep) + ui.TextWidth(c.review.options[nextOpt])
				if x+need > g.W {
					break
				}
				if sep != "" {
					x = g.Text(x, row1, g.W, sep, th.Status)
				}
				x = g.Text(x, row1, g.W, c.review.options[nextOpt], th.Status)
				nextOpt++
			}
		}
		limit := max(btns.startX-1, 0)
		x2 := 1
		firstOnRow2 := true
		for i := nextOpt; i < len(c.review.options); i++ {
			sep := ""
			if !firstOnRow2 {
				sep = " · "
			}
			need := ui.TextWidth(sep) + ui.TextWidth(c.review.options[i])
			if !firstOnRow2 && x2+need > limit {
				break
			}
			if x2 >= limit {
				break
			}
			if sep != "" {
				x2 = g.Text(x2, row2, limit, sep, th.Status)
			}
			x2 = g.Text(x2, row2, limit, c.review.options[i], th.Status)
			firstOnRow2 = false
		}
	}
	acceptStyle := ui.Style{Fg: th.Status.Bg, Bg: ui.Palette(2), Attr: ui.Bold}
	declineStyle := ui.Style{Fg: th.Status.Bg, Bg: ui.Palette(1), Attr: ui.Bold}
	g.Text(btns.accept.x, statusRow, g.W, btns.accept.label, acceptStyle)
	if btns.auto.label != "" {
		autoStyle := ui.Style{Fg: th.Status.Bg, Bg: ui.Palette(3), Attr: ui.Bold}
		g.Text(btns.auto.x, statusRow, g.W, btns.auto.label, autoStyle)
	}
	g.Text(btns.decline.x, statusRow, g.W, btns.decline.label, declineStyle)
}

// hunkAtLine returns the hunk whose display range contains line, or nil.
func (c *Core) hunkAtLine(line int) *changesetHunk {
	for i := range c.review.hunks {
		h := &c.review.hunks[i]
		if line >= h.dispStart && line < h.dispEnd {
			return h
		}
	}
	return nil
}

func unifiedDiff(oldText, newText string) []string {
	oldLines, newLines := diffLines(oldText), diffLines(newText)
	out := []string{"@@ proposed changes @@"}
	if len(oldLines)*len(newLines) > 1_000_000 {
		for _, line := range oldLines {
			out = append(out, "-"+line)
		}
		for _, line := range newLines {
			out = append(out, "+"+line)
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
	for i, j := 0, 0; i < len(oldLines) || j < len(newLines); {
		switch {
		case i < len(oldLines) && j < len(newLines) && oldLines[i] == newLines[j]:
			out = append(out, " "+oldLines[i])
			i++
			j++
		case j < len(newLines) && (i == len(oldLines) || lcs[i*width+j+1] >= lcs[(i+1)*width+j]):
			out = append(out, "+"+newLines[j])
			j++
		default:
			out = append(out, "-"+oldLines[i])
			i++
		}
	}
	return out
}

func diffLines(text string) []string {
	lines := strings.Split(text, "\n")
	if len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return lines
}
