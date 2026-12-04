package core

import (
	"strings"

	"github.com/DmitriiTrifonov/ezh/internal/git"
	"github.com/DmitriiTrifonov/ezh/internal/ui"
)

func (c *Core) openGitStatus() {
	if c.git.root == "" {
		c.fail("not a git repository")
		return
	}
	c.requestGitRefresh()
	c.palette = paletteState{kind: paletteGitStatus, width: 74}
	for _, f := range c.git.status {
		label := f.Path
		if f.OldPath != "" {
			label = f.OldPath + " → " + f.Path
		}
		item := paletteItem{
			label: label, path: c.gitAbsolute(f.Path), detail: f.Label(),
		}
		if f.Conflicted {
			item.action = paletteActionMerge
			item.detail = f.Label() + " · merge"
		}
		c.palette.all = append(c.palette.all, item)
	}
	c.palette.items = append(c.palette.items, c.palette.all...)
	if len(c.palette.items) == 0 {
		c.palette.kind = 0
		c.info("working tree clean")
	}
}

func (c *Core) openGitBranches() {
	c.git.req = &GitRequest{Kind: GitBranches}
	c.info("reading branches")
}

// SetGitBranches opens the branch picker after the session listed branches.
func (c *Core) SetGitBranches(branches []git.Branch) {
	c.palette = paletteState{kind: paletteGitBranches, width: 48}
	for _, b := range branches {
		detail := "branch"
		if b.Current {
			detail = "current"
		}
		c.palette.all = append(c.palette.all, paletteItem{
			label: b.Name, command: "git checkout " + b.Name, detail: detail,
		})
	}
	c.palette.items = append(c.palette.items, c.palette.all...)
	if len(c.palette.items) == 0 {
		c.palette.kind = 0
		c.info("no local branches")
	}
}

func (c *Core) openGitLog(path string) {
	if c.git.root == "" {
		c.fail("not a git repository")
		return
	}
	c.git.view = gitViewState{kind: gitViewLog, title: " Git Log "}
	c.git.req = &GitRequest{Kind: GitLog, Path: path}
	c.info("reading git log")
}

func (c *Core) openGitDiff(staged bool, path string) {
	if c.git.root == "" {
		c.fail("not a git repository")
		return
	}
	c.git.view = gitViewState{kind: gitViewShow, title: " Git Diff "}
	if path == "" && c.doc.Path != "" && c.gitContains(c.doc.Path) {
		path = c.doc.Path
	}
	c.git.req = &GitRequest{Kind: GitDiff, Path: path, Staged: staged}
	c.info("reading git diff")
}

// SetGitLog fills the log view. Lines are formatted once, so rendering a
// frame does not allocate.
func (c *Core) SetGitLog(commits []git.Commit) {
	if c.git.view.kind != gitViewLog {
		return
	}
	c.git.view.commits = commits
	c.git.view.lines = c.git.view.lines[:0]
	for _, commit := range commits {
		marker := "*"
		if commit.Refs != "" {
			marker = "◆"
		}
		refs := commit.Refs
		if len([]rune(refs)) > 28 {
			refs = string([]rune(refs)[:27]) + "…"
		}
		line := commit.Short + "  " + commit.Subject
		if refs != "" {
			line = commit.Short + " " + marker + " " + refs + "  " + commit.Subject
		}
		line += "  · " + commit.Author
		c.git.view.lines = append(c.git.view.lines, line)
	}
	c.git.view.selected = min(c.git.view.selected, max(len(commits)-1, 0))
	c.git.view.top = 0
}

// SetGitShow fills a scrollable patch view. When it follows the log, Esc
// returns to the log instead of closing the window.
func (c *Core) SetGitShow(commit string, lines []string) {
	if c.git.view.kind == gitViewLog {
		c.git.view.logLines = append(c.git.view.logLines[:0], c.git.view.lines...)
		c.git.view.logTop = c.git.view.top
		c.git.view.logSel = c.git.view.selected
		c.git.view.fromLog = true
	}
	c.git.view.kind = gitViewShow
	c.git.view.title = " Commit " + commit + " "
	c.git.view.lines = lines
	c.git.view.top = 0
}

// SetGitDiffText fills the diff window.
func (c *Core) SetGitDiffText(title string, lines []string) {
	c.git.view.kind = gitViewShow
	c.git.view.title = " " + title + " "
	c.git.view.lines = lines
	c.git.view.top = 0
	c.git.view.fromLog = false
}

func (c *Core) closeGitView() {
	if c.git.view.kind == gitViewShow && c.git.view.fromLog {
		c.git.view.kind = gitViewLog
		c.git.view.lines = append(c.git.view.lines[:0], c.git.view.logLines...)
		c.git.view.top = c.git.view.logTop
		c.git.view.selected = c.git.view.logSel
		c.git.view.fromLog = false
		return
	}
	c.git.view = gitViewState{}
}

func (c *Core) gitViewKey(key string) bool {
	switch key {
	case "<Esc>", "q", "Q", "й", "Й":
		c.closeGitView()
	case "j", "<Down>":
		c.gitViewMove(1)
	case "k", "<Up>":
		c.gitViewMove(-1)
	case "<PgDn>", "<C-d>":
		c.gitViewMove(max(c.textRows()-1, 1))
	case "<PgUp>", "<C-u>":
		c.gitViewMove(-max(c.textRows()-1, 1))
	case "g":
		c.git.view.top = 0
		if c.git.view.kind == gitViewLog {
			c.git.view.selected = 0
		}
	case "G":
		if c.git.view.kind == gitViewLog && len(c.git.view.commits) > 0 {
			c.git.view.selected = len(c.git.view.commits) - 1
			c.gitViewScroll()
		} else {
			c.git.view.top = max(len(c.git.view.lines)-c.textRows(), 0)
		}
	case "<CR>":
		if c.git.view.kind == gitViewLog && c.git.view.selected < len(c.git.view.commits) {
			commit := c.git.view.commits[c.git.view.selected]
			c.git.req = &GitRequest{Kind: GitShow, Commit: commit.Hash}
			c.info("reading commit " + commit.Short)
		}
	default:
		return false
	}
	return true
}

func (c *Core) gitViewMove(delta int) {
	if c.git.view.kind == gitViewLog {
		if len(c.git.view.commits) == 0 {
			return
		}
		c.git.view.selected = min(max(c.git.view.selected+delta, 0), len(c.git.view.commits)-1)
		c.gitViewScroll()
		return
	}
	rows := max(c.textRows()-2, 1)
	c.git.view.top = min(max(c.git.view.top+delta, 0), max(len(c.git.view.lines)-rows, 0))
}

func (c *Core) gitViewScroll() {
	rows := max(c.textRows()-2, 1)
	if c.git.view.selected < c.git.view.top {
		c.git.view.top = c.git.view.selected
	}
	if c.git.view.selected >= c.git.view.top+rows {
		c.git.view.top = c.git.view.selected - rows + 1
	}
}

func (c *Core) renderGitView(g *ui.Grid) ui.Cursor {
	rows := max(g.H-2, 1)
	g.Fill(0, 0, g.W, g.H, ' ', c.theme.Text)
	g.Fill(0, 0, g.W, 1, ' ', c.theme.ModeNormal)
	g.Text(0, 0, g.W, c.git.view.title, c.theme.ModeNormal)
	if c.git.view.kind == gitViewLog {
		for row := 0; row < rows; row++ {
			index := c.git.view.top + row
			if index >= len(c.git.view.lines) {
				break
			}
			st := c.theme.Text
			if index == c.git.view.selected {
				st = c.theme.Selection
				st.Attr |= ui.Reverse
			}
			g.Fill(0, 1+row, g.W, 1, ' ', st)
			g.Text(2, 1+row, g.W, c.git.view.lines[index], st)
		}
	} else {
		for row := 0; row < rows; row++ {
			index := c.git.view.top + row
			if index >= len(c.git.view.lines) {
				break
			}
			line := c.git.view.lines[index]
			st := c.theme.Text
			switch {
			case strings.HasPrefix(line, "+"):
				st = c.theme.GitAdded
			case strings.HasPrefix(line, "-"):
				st = c.theme.GitDeleted
			case strings.HasPrefix(line, "@@"), strings.HasPrefix(line, "commit "):
				st = c.theme.Syntax[4]
			}
			g.Text(0, 1+row, g.W, line, st)
		}
	}
	g.Fill(0, g.H-1, g.W, 1, ' ', c.theme.Status)
	hint := " j/k scroll · Esc close "
	if c.git.view.kind == gitViewLog {
		hint = " j/k select · Enter diff · Esc close "
	}
	g.Text(0, g.H-1, g.W, hint, c.theme.Status)
	return ui.Cursor{Shape: ui.CursorHidden}
}

func (c *Core) openCommit(message string) {
	if c.git.root == "" {
		c.fail("not a git repository")
		return
	}
	c.requestGitRefresh()
	c.git.commit = commitState{
		active:  true,
		message: []rune(message),
		focus:   0,
	}
	c.syncCommitFiles()
	if len(c.git.commit.files) == 0 {
		c.info("nothing to commit; edit a file first")
	}
}

// syncCommitFiles refreshes the checklist while keeping inclusions the user
// already toggled.
func (c *Core) syncCommitFiles() {
	included := make(map[string]bool, len(c.git.commit.files))
	for _, f := range c.git.commit.files {
		included[f.path] = f.included
	}
	files := c.git.commit.files[:0]
	for _, f := range c.git.status {
		if f.Ignored {
			continue
		}
		include := true
		if value, ok := included[f.Path]; ok {
			include = value
		}
		files = append(files, commitFile{path: f.Path, included: include, status: f.Label()})
	}
	c.git.commit.files = files
	c.git.commit.selected = min(max(c.git.commit.selected, 0), max(len(files)-1, 0))
	c.git.commit.top = min(c.git.commit.top, max(len(files)-1, 0))
}

func (c *Core) commitKey(key string) {
	if c.git.commit.busy && key != "<Esc>" {
		return
	}
	switch key {
	case "<Esc>", "<C-c>":
		c.git.commit = commitState{}
	case "<Tab>":
		c.git.commit.focus = 1 - c.git.commit.focus
	case "<C-s>", "<C-CR>":
		c.startCommit()
	case "<C-a>", "<A-a>":
		c.git.commit.amend = !c.git.commit.amend
	case "<Up>":
		if c.git.commit.focus == 0 {
			c.commitMove(-1)
		}
	case "<Down>":
		if c.git.commit.focus == 0 {
			c.commitMove(1)
		}
	case "j":
		if c.git.commit.focus == 0 {
			c.commitMove(1)
			return
		}
		c.commitInput(key)
	case "k":
		if c.git.commit.focus == 0 {
			c.commitMove(-1)
			return
		}
		c.commitInput(key)
	case "<PgUp>":
		if c.git.commit.focus == 0 {
			c.commitMove(-8)
		}
	case "<PgDn>":
		if c.git.commit.focus == 0 {
			c.commitMove(8)
		}
	case " ":
		if c.git.commit.focus == 0 {
			c.commitToggle()
			return
		}
		c.commitInput(key)
	case "<CR>":
		if c.git.commit.focus == 0 {
			c.commitToggle()
			return
		}
		c.commitInput(key)
	case "a", "A":
		if c.git.commit.focus == 0 {
			c.commitToggleAll()
			return
		}
		c.commitInput(key)
	default:
		if c.git.commit.focus == 0 {
			return
		}
		c.commitInput(key)
	}
}

func (c *Core) commitInput(key string) {
	switch key {
	case "<BS>":
		if len(c.git.commit.message) > 0 {
			c.git.commit.message = c.git.commit.message[:len(c.git.commit.message)-1]
		}
	case "<C-u>":
		c.git.commit.message = c.git.commit.message[:0]
	default:
		if r := keyText(key); r != 0 {
			c.git.commit.message = append(c.git.commit.message, r)
		}
	}
}

func (c *Core) commitMove(delta int) {
	if len(c.git.commit.files) == 0 {
		return
	}
	c.git.commit.selected = min(max(c.git.commit.selected+delta, 0), len(c.git.commit.files)-1)
	rows := c.commitListRows()
	if c.git.commit.selected < c.git.commit.top {
		c.git.commit.top = c.git.commit.selected
	}
	if c.git.commit.selected >= c.git.commit.top+rows {
		c.git.commit.top = c.git.commit.selected - rows + 1
	}
}

func (c *Core) commitToggle() {
	if c.git.commit.selected < 0 || c.git.commit.selected >= len(c.git.commit.files) {
		return
	}
	f := &c.git.commit.files[c.git.commit.selected]
	f.included = !f.included
}

func (c *Core) commitToggleAll() {
	all := false
	for _, f := range c.git.commit.files {
		if !f.included {
			all = true
			break
		}
	}
	for i := range c.git.commit.files {
		c.git.commit.files[i].included = all
	}
}

func (c *Core) startCommit() {
	if c.git.commit.busy {
		return
	}
	message := strings.TrimSpace(string(c.git.commit.message))
	if message == "" {
		c.git.commit.err = "a commit message is required"
		return
	}
	var paths []string
	for _, f := range c.git.commit.files {
		if f.included {
			paths = append(paths, f.path)
		}
	}
	if len(paths) == 0 && !c.git.commit.amend {
		c.git.commit.err = "select at least one file"
		return
	}
	c.git.commit.busy = true
	c.git.commit.err = ""
	c.git.req = &GitRequest{
		Kind: GitCommit, Message: message, Paths: paths, Amend: c.git.commit.amend,
	}
}

// CommitSucceeded closes the commit window after the session committed.
func (c *Core) CommitSucceeded(hash string) {
	c.git.commit = commitState{}
	short := hash
	if len(short) > 7 {
		short = short[:7]
	}
	c.info("committed " + short)
	c.requestGitRefresh()
}

// CommitFailed keeps the window open with the error.
func (c *Core) CommitFailed(err error) {
	c.git.commit.busy = false
	if err == nil {
		c.git.commit.err = ""
		return
	}
	c.git.commit.err = err.Error()
	c.fail("commit: " + err.Error())
}

func (c *Core) commitRect() (int, int, int, int) {
	width := min(min(max(c.w-4, 10), 86), c.w)
	height := min(min(max(c.h-4, 8), 26), c.h)
	return max((c.w-width)/2, 0), max((c.h-height)/2, 0), width, height
}

func (c *Core) commitListRows() int {
	_, _, _, height := c.commitRect()
	return max((height-7)*2/3, 1)
}

func (c *Core) renderCommit(g *ui.Grid) ui.Cursor {
	x, y, width, height := c.commitRect()
	th := &c.theme
	g.Fill(x, y, width, height, ' ', th.Status)
	g.Fill(x, y, width, 1, ' ', th.ModeNormal)
	title := " Commit · " + c.git.branch
	if c.git.commit.amend {
		title += " · amend"
	}
	title += " "
	g.Text(x, y, x+width, title, th.ModeNormal)
	g.Fill(x, y+1, width, 1, ' ', th.StatusDim)
	g.Text(x+1, y+1, x+width, "Space toggle · a all · Tab message · Ctrl-s commit · Esc cancel", th.StatusDim)

	listRows := c.commitListRows()
	if len(c.git.commit.files) == 0 {
		empty := "no changed files"
		if c.git.commit.amend {
			empty = "no changed files — amend the last commit"
		}
		g.Text(x+2, y+2, x+width, empty, th.StatusDim)
	}
	for row := 0; row < listRows; row++ {
		index := c.git.commit.top + row
		if index >= len(c.git.commit.files) {
			break
		}
		f := &c.git.commit.files[index]
		st := th.Status
		if index == c.git.commit.selected && c.git.commit.focus == 0 {
			st = th.Selection
			st.Attr |= ui.Reverse
		}
		g.Fill(x, y+2+row, width, 1, ' ', st)
		box := "[ ]"
		if f.included {
			box = "[x]"
		}
		cx := g.Text(x+1, y+2+row, x+width-1, box, st)
		cx = g.Text(cx+1, y+2+row, x+width-1, f.status, st)
		g.Text(cx+2, y+2+row, x+width-1, f.path, st)
	}

	messageTop := y + 2 + listRows
	g.Fill(x, messageTop, width, 1, ' ', th.StatusDim)
	g.Text(x+1, messageTop, x+width, "Message (Tab to edit, Enter for a new line)", th.StatusDim)
	messageRows := max(height-(messageTop-y)-3, 1)
	for row := 0; row < messageRows; row++ {
		g.Text(x+1, messageTop+1+row, x+width-1, "│", th.StatusDim)
	}
	lineNo, col := 0, 0
	for _, r := range c.git.commit.message {
		if r == '\n' {
			lineNo++
			col = 0
			continue
		}
		if lineNo < messageRows {
			g.SetRune(x+3+col, messageTop+1+lineNo, x+width-1, r, th.Text)
		}
		col += ui.RuneWidth(r)
	}
	cursor := ui.Cursor{Shape: ui.CursorHidden}
	if c.git.commit.focus == 1 {
		cursor = ui.Cursor{X: min(x+3+col, x+width-2), Y: messageTop + 1 + min(lineNo, messageRows-1), Shape: ui.CursorBar}
	}

	footer := y + height - 1
	g.Fill(x, footer, width, 1, ' ', th.Status)
	if c.git.commit.busy {
		g.Text(x+1, footer, x+width, "committing…", th.Status)
	} else if c.git.commit.err != "" {
		g.Text(x+1, footer, x+width, c.git.commit.err, th.Error)
	} else {
		g.Text(x+1, footer, x+width, "Ctrl-s commits · Ctrl-a amends · Esc closes", th.StatusDim)
	}
	return cursor
}

// gitBlameAt returns the inline blame text for a zero-based line.
func (c *Core) gitBlameAt(line int) string {
	if !c.git.showBlame || c.git.blamePath != c.doc.Path || c.git.blameLine != line+1 {
		return ""
	}
	return c.git.blameText
}

// gitMarkGlyph returns the gutter sign for a zero-based line.
func (c *Core) gitMarkGlyph(line int) (rune, ui.Style) {
	switch c.gitMarkAt(line) {
	case gitMarkAdded:
		return '+', c.theme.GitAdded
	case gitMarkModified:
		return '~', c.theme.GitModified
	case gitMarkDeleted:
		return '-', c.theme.GitDeleted
	}
	return 0, ui.Style{}
}
