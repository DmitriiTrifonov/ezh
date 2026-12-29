package core

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/DmitriiTrifonov/ezh/internal/git"
	"github.com/DmitriiTrifonov/ezh/internal/ui"
)

// gitPanelID is the tile id of the git tool window.
const gitPanelID = "git"

// gitOpen reports whether the git view is docked as a tile.
func (c *Core) gitOpen() bool { return c.terminalIndex(gitPanelID) >= 0 }

// gitFocused reports whether the git tile has keyboard focus.
func (c *Core) gitFocused() bool { return c.terminal.id == gitPanelID }

// gitHeaderRows returns how many top rows inside the git tile content rect are
// occupied by the toolbar and optional inline form / branch action bar.
func (c *Core) gitHeaderRows(contentRows int) int {
	if contentRows < 2 {
		return 0
	}
	if c.git.branchForm.active && contentRows >= 3 {
		return 2
	}
	if c.git.view.kind == gitViewBranches && contentRows >= 4 {
		return 2
	}
	return 1
}

// gitRows is the number of scrollable list rows visible in the git tile.
func (c *Core) gitRows() int {
	if index := c.terminalIndex(gitPanelID); index >= 0 {
		_, _, _, h := c.terminalRect(index)
		content := max(h-1, 1)
		return max(content-c.gitHeaderRows(content), 1)
	}
	content := max(c.textRows()-2, 1)
	return max(content-c.gitHeaderRows(content), 1)
}

// SetGitBusy updates the in-progress git operation label shown in the git tile
// status bar.
func (c *Core) SetGitBusy(text string) {
	if c.git.busy == text {
		return
	}
	c.git.busy = text
	c.updateGitTileStatus()
}

func (c *Core) updateGitTileStatus() {
	title := strings.TrimSpace(c.git.view.title)
	if title == "" {
		title = "Git"
	}
	var b strings.Builder
	b.WriteByte(' ')
	b.WriteString(title)
	if c.git.summary != "" {
		b.WriteString(" · ")
		b.WriteString(c.git.summary)
	}
	if c.git.busy != "" {
		b.WriteString(" · ")
		b.WriteString(c.git.busy)
	}
	b.WriteByte(' ')
	c.git.tileStatus = b.String()
}

func (c *Core) gitTileStatusLine() string {
	if c.git.tileStatus != "" {
		return c.git.tileStatus
	}
	if c.git.view.title != "" {
		return c.git.view.title
	}
	return " Git "
}

// showGitPanel docks the git view as a tile and focuses it.
func (c *Core) showGitPanel(focus bool) {
	c.updateGitTileStatus()
	c.showPanel(terminalState{id: gitPanelID, title: "Git", status: c.gitTileStatusLine(), kind: panelGit})
	if !focus {
		c.FocusEditor()
	}
}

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
	if c.git.root == "" {
		c.fail("not a git repository")
		return
	}
	c.git.openBranchPalette = true
	c.git.req = &GitRequest{Kind: GitBranches}
	c.info("reading branches")
}

// openGitBranchesTile switches the git tile to the interactive Branches view.
func (c *Core) openGitBranchesTile() {
	if c.git.root == "" {
		c.fail("not a git repository")
		return
	}
	c.git.view.kind = gitViewBranches
	c.git.view.title = " Git Branches "
	c.git.view.fromLog = false
	c.git.openBranchPalette = false
	c.ensureBranchSelection()
	c.git.req = &GitRequest{Kind: GitBranches}
	c.showGitPanel(true)
}

// UpdateGitBranches refreshes the cached local and remote branches used by the
// git tile and base-branch picker without opening a modal palette.
func (c *Core) UpdateGitBranches(branches []git.Branch) {
	prevName := ""
	if b, ok := c.selectedBranch(); ok {
		prevName = b.Name
	}
	c.git.branches = append(c.git.branches[:0], branches...)
	c.rebuildBranchRows()
	if prevName != "" {
		for i, row := range c.git.branchRows {
			if !row.header && row.branch.Name == prevName {
				c.git.branchSelected = i
				break
			}
		}
	}
	c.ensureBranchSelection()
	if c.git.branchForm.active && (c.git.branchForm.base == "" || c.git.branchForm.base == "HEAD") {
		if base := c.defaultBranchBase(); base != "" {
			c.setBranchFormBase(base)
		}
	}
}

func (c *Core) rebuildBranchRows() {
	rows := c.git.branchRows[:0]
	var local, remote []git.Branch
	for _, b := range c.git.branches {
		if b.Remote {
			remote = append(remote, b)
		} else {
			local = append(local, b)
		}
	}
	if len(local) > 0 {
		rows = append(rows, gitBranchRow{header: true, label: "Local"})
		for _, b := range local {
			rows = append(rows, gitBranchRow{label: formatBranchRow(b), branch: b})
		}
	}
	if len(remote) > 0 {
		rows = append(rows, gitBranchRow{header: true, label: "Remote"})
		for _, b := range remote {
			rows = append(rows, gitBranchRow{label: formatBranchRow(b), branch: b})
		}
	}
	c.git.branchRows = rows
}

func formatBranchRow(b git.Branch) string {
	var out strings.Builder
	if b.Current {
		out.WriteString("* ")
	} else {
		out.WriteString("  ")
	}
	out.WriteString(b.Name)
	nameW := ui.TextWidth(b.Name)
	pad := 22 - nameW
	if pad < 2 {
		pad = 2
	}
	for range pad {
		out.WriteByte(' ')
	}
	if b.Hash != "" {
		out.WriteString(b.Hash)
		if b.Subject != "" {
			out.WriteString("  ")
		}
	}
	if b.Subject != "" {
		subj := b.Subject
		if len([]rune(subj)) > 64 {
			subj = string([]rune(subj)[:63]) + "…"
		}
		out.WriteString(subj)
	}
	if b.Upstream != "" {
		out.WriteString("  [")
		out.WriteString(b.Upstream)
		out.WriteByte(']')
	}
	return out.String()
}

func (c *Core) ensureBranchSelection() {
	if len(c.git.branchRows) == 0 {
		c.git.branchSelected = 0
		c.git.branchTop = 0
		return
	}
	if c.git.branchSelected >= 0 && c.git.branchSelected < len(c.git.branchRows) && !c.git.branchRows[c.git.branchSelected].header {
		c.gitBranchScroll()
		return
	}
	for i, row := range c.git.branchRows {
		if !row.header && row.branch.Current {
			c.git.branchSelected = i
			c.gitBranchScroll()
			return
		}
	}
	for i, row := range c.git.branchRows {
		if !row.header {
			c.git.branchSelected = i
			c.gitBranchScroll()
			return
		}
	}
	c.git.branchSelected = 0
	c.git.branchTop = 0
}

func (c *Core) selectedBranch() (git.Branch, bool) {
	if c.git.branchSelected < 0 || c.git.branchSelected >= len(c.git.branchRows) {
		return git.Branch{}, false
	}
	row := c.git.branchRows[c.git.branchSelected]
	if row.header {
		return git.Branch{}, false
	}
	return row.branch, true
}

// SetGitBranches updates cached branches and opens the branch picker palette
// when requested by `:git branch`.
func (c *Core) SetGitBranches(branches []git.Branch) {
	c.UpdateGitBranches(branches)
	if !c.git.openBranchPalette {
		return
	}
	c.git.openBranchPalette = false
	c.palette = paletteState{kind: paletteGitBranches, width: 52}
	for _, b := range branches {
		detail := "branch"
		switch {
		case b.Current:
			detail = "current"
		case b.Remote:
			detail = "remote"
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

func (c *Core) gitFetch() {
	if c.git.root == "" {
		c.fail("not a git repository")
		return
	}
	c.SetGitBusy("fetching…")
	c.git.req = &GitRequest{Kind: GitFetch}
	c.info("fetching remotes…")
}

func (c *Core) gitPull() {
	if c.git.root == "" {
		c.fail("not a git repository")
		return
	}
	c.SetGitBusy("pulling…")
	c.git.req = &GitRequest{Kind: GitPull}
	c.info("pulling upstream…")
}

func (c *Core) gitPush() {
	if c.git.root == "" {
		c.fail("not a git repository")
		return
	}
	c.SetGitBusy("pushing…")
	c.git.req = &GitRequest{Kind: GitPush}
	c.info("pushing branch…")
}

func (c *Core) gitCheckout(branch string) {
	if c.git.root == "" {
		c.fail("not a git repository")
		return
	}
	c.SetGitBusy("switching…")
	c.git.req = &GitRequest{Kind: GitCheckout, Branch: branch}
	c.info("switching to " + branch)
}

func (c *Core) gitCreateBranch(branch, base string) {
	if c.git.root == "" {
		c.fail("not a git repository")
		return
	}
	c.SetGitBusy("creating branch…")
	c.git.req = &GitRequest{Kind: GitCreateBranch, Branch: branch, Base: base}
	if base != "" {
		c.info("creating branch " + branch + " from " + base)
	} else {
		c.info("creating branch " + branch)
	}
}

func (c *Core) gitDeleteBranch(branch string, force bool) {
	if c.git.root == "" {
		c.fail("not a git repository")
		return
	}
	c.SetGitBusy("deleting branch…")
	c.git.req = &GitRequest{Kind: GitDeleteBranch, Branch: branch, Force: force}
	c.info("deleting branch " + branch)
}

func (c *Core) gitMergeBranch(branch string) {
	if c.git.root == "" {
		c.fail("not a git repository")
		return
	}
	c.SetGitBusy("merging…")
	c.git.req = &GitRequest{Kind: GitMergeBranch, Branch: branch}
	c.info("merging " + branch)
}

func (c *Core) gitRebaseBranch(branch string) {
	if c.git.root == "" {
		c.fail("not a git repository")
		return
	}
	c.SetGitBusy("rebasing…")
	c.git.req = &GitRequest{Kind: GitRebaseBranch, Branch: branch}
	c.info("rebasing onto " + branch)
}

func (c *Core) gitStash(message string) {
	if c.git.root == "" {
		c.fail("not a git repository")
		return
	}
	c.SetGitBusy("stashing…")
	c.git.req = &GitRequest{Kind: GitStash, Message: message}
	c.info("stashing changes")
}

func (c *Core) gitStashPop() {
	if c.git.root == "" {
		c.fail("not a git repository")
		return
	}
	c.SetGitBusy("restoring stash…")
	c.git.req = &GitRequest{Kind: GitStashPop}
	c.info("restoring stash")
}

func (c *Core) defaultBranchBase() string {
	for _, preferred := range []string{"origin/main", "origin/master", "main", "master"} {
		for _, b := range c.git.branches {
			if b.Name == preferred {
				return preferred
			}
		}
	}
	if c.git.branch != "" && c.git.branch != "(detached)" {
		return c.git.branch
	}
	return "HEAD"
}

func formatBranchBaseLabel(base string) string {
	if base == "" {
		base = "HEAD"
	}
	runes := []rune(base)
	if len(runes) > 22 {
		base = string(runes[:21]) + "…"
	}
	return " " + base + " ▾ "
}

func (c *Core) setBranchFormBase(base string) {
	c.git.branchForm.base = base
	c.git.branchForm.baseLabel = formatBranchBaseLabel(base)
}

func (c *Core) openGitBranchForm(base string) {
	if c.git.root == "" {
		c.fail("not a git repository")
		return
	}
	if base == "" {
		base = c.defaultBranchBase()
	}
	c.git.branchForm = gitBranchForm{
		active:    true,
		base:      base,
		baseLabel: formatBranchBaseLabel(base),
		name:      c.git.branchForm.name[:0],
	}
	if !c.gitOpen() {
		c.openGitBranchesTile()
	} else {
		c.FocusTerminal(gitPanelID)
		if len(c.git.branches) == 0 {
			c.git.openBranchPalette = false
			c.git.req = &GitRequest{Kind: GitBranches}
		}
	}
}

func (c *Core) submitBranchForm() {
	name := strings.TrimSpace(string(c.git.branchForm.name))
	if name == "" {
		c.fail("branch name is required")
		return
	}
	base := strings.TrimSpace(c.git.branchForm.base)
	if base == "HEAD" {
		base = ""
	}
	c.git.branchForm = gitBranchForm{}
	c.gitCreateBranch(name, base)
}

func (c *Core) openGitBasePicker(x, y int) {
	c.palette = paletteState{
		kind:  paletteGitBase,
		title: " New branch from ",
		x:     x,
		y:     y,
		width: 44,
	}
	added := make(map[string]bool, len(c.git.branches)+2)
	addBranch := func(name, detail string) {
		if name == "" || added[name] {
			return
		}
		added[name] = true
		c.palette.all = append(c.palette.all, paletteItem{label: name, detail: detail})
	}
	for _, preferred := range []string{"origin/main", "origin/master", "main", "master"} {
		for _, b := range c.git.branches {
			if b.Name == preferred {
				detail := "default"
				if b.Remote {
					detail = "default · remote"
				}
				addBranch(b.Name, detail)
			}
		}
	}
	for _, b := range c.git.branches {
		if b.Current {
			addBranch(b.Name, "current")
		}
	}
	for _, b := range c.git.branches {
		if !b.Remote {
			addBranch(b.Name, "local")
		}
	}
	for _, b := range c.git.branches {
		if b.Remote {
			addBranch(b.Name, "remote")
		}
	}
	if len(c.palette.all) == 0 {
		if c.git.branch != "" && c.git.branch != "(detached)" {
			addBranch(c.git.branch, "current")
		} else {
			addBranch("HEAD", "HEAD")
		}
	}
	c.filterPalette()
}

const (
	gitMenuCheckout = iota + 1
	gitMenuNewBranchFrom
	gitMenuMerge
	gitMenuRebase
	gitMenuDeletePrompt
	gitMenuDeleteSafe
	gitMenuDeleteForce
	gitMenuShowCommit
	gitMenuCompare
)

func (c *Core) openGitBranchContext(b git.Branch, x, y int) {
	c.git.menuBranch = b
	c.palette = paletteState{
		kind:  paletteGitBranch,
		title: " " + b.Name + " ",
		x:     x,
		y:     y,
		width: 34,
	}
	if !b.Current {
		c.palette.all = append(c.palette.all, paletteItem{
			label: "Checkout " + b.Name, action: gitMenuCheckout,
		})
	}
	c.palette.all = append(c.palette.all, paletteItem{
		label: "New branch from " + b.Name + "…", action: gitMenuNewBranchFrom,
	})
	if !b.Current {
		cur := c.git.branch
		if cur == "" {
			cur = "HEAD"
		}
		c.palette.all = append(c.palette.all,
			paletteItem{label: "Merge into " + cur, action: gitMenuMerge},
			paletteItem{label: "Rebase " + cur + " onto " + b.Name, action: gitMenuRebase},
			paletteItem{label: "Compare with " + cur, action: gitMenuCompare},
		)
	}
	if !b.Current && !b.Remote {
		c.palette.all = append(c.palette.all, paletteItem{
			label: "Delete " + b.Name + "…", action: gitMenuDeletePrompt,
		})
	}
	c.palette.items = append(c.palette.items, c.palette.all...)
}

func (c *Core) openGitDeleteBranchConfirm(b git.Branch, x, y int) {
	c.git.menuBranch = b
	c.palette = paletteState{
		kind:  paletteGitDeleteBranch,
		title: " Delete branch " + b.Name + "? ",
		x:     x,
		y:     y,
		width: 34,
	}
	c.palette.all = append(c.palette.all,
		paletteItem{label: "Delete (-d)", action: gitMenuDeleteSafe},
		paletteItem{label: "Force delete (-D)", action: gitMenuDeleteForce},
		paletteItem{label: "Cancel"},
	)
	c.palette.items = append(c.palette.items, c.palette.all...)
	c.palette.selected = 2
}

func (c *Core) gitBranchContextAction(item paletteItem) {
	b := c.git.menuBranch
	switch item.action {
	case gitMenuCheckout:
		c.gitCheckout(b.Name)
	case gitMenuNewBranchFrom:
		c.openGitBranchForm(b.Name)
	case gitMenuMerge:
		c.gitMergeBranch(b.Name)
	case gitMenuRebase:
		c.gitRebaseBranch(b.Name)
	case gitMenuCompare:
		cur := c.git.branch
		if cur == "" {
			cur = "HEAD"
		}
		c.git.req = &GitRequest{Kind: GitDiffRefs, RefA: cur, RefB: b.Name}
		c.info("diffing " + cur + " → " + b.Name)
	case gitMenuDeletePrompt:
		c.openGitDeleteBranchConfirm(b, c.palette.x, c.palette.y)
	case gitMenuDeleteSafe:
		c.gitDeleteBranch(b.Name, false)
	case gitMenuDeleteForce:
		c.gitDeleteBranch(b.Name, true)
	}
}

func (c *Core) openGitCommitContext(commit git.Commit, x, y int) {
	c.git.menuCommit = commit
	c.palette = paletteState{
		kind:  paletteGitCommit,
		title: " Commit " + commit.Short + " ",
		x:     x,
		y:     y,
		width: 32,
	}
	c.palette.all = append(c.palette.all,
		paletteItem{label: "Show commit " + commit.Short, action: gitMenuShowCommit},
		paletteItem{label: "New branch from " + commit.Short + "…", action: gitMenuNewBranchFrom},
	)
	c.palette.items = append(c.palette.items, c.palette.all...)
}

func (c *Core) gitCommitContextAction(item paletteItem) {
	commit := c.git.menuCommit
	switch item.action {
	case gitMenuShowCommit:
		c.git.req = &GitRequest{Kind: GitShow, Commit: commit.Hash}
		c.info("reading commit " + commit.Short)
	case gitMenuNewBranchFrom:
		c.openGitBranchForm(commit.Short)
	}
}

func (c *Core) openGitLog(path string) {
	if c.git.root == "" {
		c.fail("not a git repository")
		return
	}
	c.git.view = gitViewState{kind: gitViewLog, title: " Git Log ", logPath: path}
	c.git.req = &GitRequest{Kind: GitLog, Path: path}
	c.showGitPanel(true)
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
	c.showGitPanel(true)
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
	c.git.view.top = min(c.git.view.top, max(len(commits)-1, 0))
	c.gitViewScroll()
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
	c.updateGitTileStatus()
}

// SetGitDiffText fills the diff window.
func (c *Core) SetGitDiffText(title string, lines []string) {
	c.git.view.kind = gitViewShow
	c.git.view.title = " " + title + " "
	c.git.view.lines = lines
	c.git.view.top = 0
	c.git.view.fromLog = false
	c.showGitPanel(true)
}

func (c *Core) closeGitView() {
	if c.git.branchForm.active {
		c.git.branchForm = gitBranchForm{}
		return
	}
	if c.git.view.kind == gitViewShow && c.git.view.fromLog {
		c.git.view.kind = gitViewLog
		c.git.view.title = " Git Log "
		c.git.view.lines = append(c.git.view.lines[:0], c.git.view.logLines...)
		c.git.view.top = c.git.view.logTop
		c.git.view.selected = c.git.view.logSel
		c.git.view.fromLog = false
		c.updateGitTileStatus()
		return
	}
	c.git.view = gitViewState{}
	c.git.branchForm = gitBranchForm{}
	c.updateGitTileStatus()
	c.CloseTerminal(gitPanelID)
}

func (c *Core) gitBranchFormKey(key string) {
	switch key {
	case "<Esc>", "<C-c>":
		c.git.branchForm = gitBranchForm{}
	case "<CR>":
		c.submitBranchForm()
	case "<Tab>":
		c.openGitBasePicker(0, 0)
	case "<BS>":
		if len(c.git.branchForm.name) > 0 {
			c.git.branchForm.name = c.git.branchForm.name[:len(c.git.branchForm.name)-1]
		}
	case "<C-u>":
		c.git.branchForm.name = c.git.branchForm.name[:0]
	default:
		if r := keyText(key); r != 0 && r != '\n' {
			c.git.branchForm.name = append(c.git.branchForm.name, r)
		}
	}
}

// gitTileKey handles keys while the git tile is focused.
func (c *Core) gitTileKey(key string) {
	if c.git.branchForm.active {
		c.gitBranchFormKey(key)
		return
	}
	switch key {
	case "<Esc>", "q", "Q", "й", "Й":
		c.closeGitView()
	case "<Tab>":
		if c.git.view.kind == gitViewBranches {
			c.openGitLog(c.git.view.logPath)
		} else {
			c.openGitBranchesTile()
		}
	case "1":
		c.openGitLog(c.git.view.logPath)
	case "2", "b":
		c.openGitBranchesTile()
	case "f":
		c.gitFetch()
	case "p":
		c.gitPull()
	case "P":
		c.gitPush()
	case "n", "+":
		base := ""
		if c.git.view.kind == gitViewBranches {
			if b, ok := c.selectedBranch(); ok {
				base = b.Name
			}
		}
		c.openGitBranchForm(base)
	case "c":
		c.openCommit("")
	case "s":
		c.gitStash("")
	case "S":
		c.gitStashPop()
	case "r":
		c.requestGitRefresh()
		c.info("refreshing git")
	case "m":
		if c.git.view.kind == gitViewBranches {
			if b, ok := c.selectedBranch(); ok && !b.Current {
				c.gitMergeBranch(b.Name)
			}
		}
	case "R":
		if c.git.view.kind == gitViewBranches {
			if b, ok := c.selectedBranch(); ok && !b.Current {
				c.gitRebaseBranch(b.Name)
			}
		}
	case "d":
		if c.git.view.kind == gitViewBranches {
			if b, ok := c.selectedBranch(); ok && !b.Current && !b.Remote {
				c.openGitDeleteBranchConfirm(b, 0, 0)
			}
		}
	case "j", "<Down>":
		c.gitViewMove(1)
	case "k", "<Up>":
		c.gitViewMove(-1)
	case "<PgDn>", "<C-d>":
		c.gitViewMove(max(c.gitRows(), 1))
	case "<PgUp>", "<C-u>":
		c.gitViewMove(-max(c.gitRows(), 1))
	case "g":
		if c.git.view.kind == gitViewBranches {
			c.git.branchSelected = 0
			c.git.branchTop = 0
			c.ensureBranchSelection()
			return
		}
		c.git.view.top = 0
		if c.git.view.kind == gitViewLog {
			c.git.view.selected = 0
		}
	case "G":
		if c.git.view.kind == gitViewBranches {
			for i := len(c.git.branchRows) - 1; i >= 0; i-- {
				if !c.git.branchRows[i].header {
					c.git.branchSelected = i
					c.gitBranchScroll()
					break
				}
			}
			return
		}
		if c.git.view.kind == gitViewLog && len(c.git.view.commits) > 0 {
			c.git.view.selected = len(c.git.view.commits) - 1
			c.gitViewScroll()
		} else {
			c.git.view.top = max(len(c.git.view.lines)-c.gitRows(), 0)
		}
	case "<CR>":
		if c.git.view.kind == gitViewBranches {
			if b, ok := c.selectedBranch(); ok && !b.Current {
				c.gitCheckout(b.Name)
			}
			return
		}
		if c.git.view.kind == gitViewLog && c.git.view.selected < len(c.git.view.commits) {
			commit := c.git.view.commits[c.git.view.selected]
			c.git.req = &GitRequest{Kind: GitShow, Commit: commit.Hash}
			c.info("reading commit " + commit.Short)
		}
	}
}

func (c *Core) gitViewMove(delta int) {
	if c.git.view.kind == gitViewBranches {
		c.gitBranchMove(delta)
		return
	}
	if c.git.view.kind == gitViewLog {
		if len(c.git.view.commits) == 0 {
			return
		}
		c.git.view.selected = min(max(c.git.view.selected+delta, 0), len(c.git.view.commits)-1)
		c.gitViewScroll()
		return
	}
	rows := c.gitRows()
	c.git.view.top = min(max(c.git.view.top+delta, 0), max(len(c.git.view.lines)-rows, 0))
}

func (c *Core) gitBranchMove(delta int) {
	n := len(c.git.branchRows)
	if n == 0 || delta == 0 {
		return
	}
	step := 1
	if delta < 0 {
		step = -1
		delta = -delta
	}
	cur := c.git.branchSelected
	for range delta {
		next := cur + step
		for next >= 0 && next < n && c.git.branchRows[next].header {
			next += step
		}
		if next < 0 || next >= n {
			break
		}
		cur = next
	}
	c.git.branchSelected = cur
	c.gitBranchScroll()
}

func (c *Core) gitBranchScroll() {
	rows := c.gitRows()
	if c.git.branchSelected < c.git.branchTop {
		c.git.branchTop = c.git.branchSelected
	}
	if c.git.branchSelected >= c.git.branchTop+rows {
		c.git.branchTop = c.git.branchSelected - rows + 1
	}
	if c.git.branchTop == 1 && len(c.git.branchRows) > 0 && c.git.branchRows[0].header && c.git.branchSelected == 1 {
		c.git.branchTop = 0
	}
}

func (c *Core) gitViewScroll() {
	rows := c.gitRows()
	if c.git.view.selected < c.git.view.top {
		c.git.view.top = c.git.view.selected
	}
	if c.git.view.selected >= c.git.view.top+rows {
		c.git.view.top = c.git.view.selected - rows + 1
	}
}

func (c *Core) triggerGitButton(btn gitButtonHit, mx, my int) {
	switch btn.action {
	case gitBtnLog:
		c.openGitLog(c.git.view.logPath)
	case gitBtnBranches:
		c.openGitBranchesTile()
	case gitBtnBack:
		c.closeGitView()
	case gitBtnFetch:
		c.gitFetch()
	case gitBtnPull:
		c.gitPull()
	case gitBtnPush:
		c.gitPush()
	case gitBtnNewBranch:
		c.openGitBranchForm("")
	case gitBtnCommit:
		c.openCommit("")
	case gitBtnStash:
		c.gitStash("")
	case gitBtnStashPop:
		c.gitStashPop()
	case gitBtnRefresh:
		c.requestGitRefresh()
		c.info("refreshing git")
	case gitBtnFormBase:
		c.openGitBasePicker(btn.x, btn.y+1)
	case gitBtnFormCreate:
		c.submitBranchForm()
	case gitBtnFormCancel:
		c.git.branchForm = gitBranchForm{}
	case gitBtnBranchCheckout:
		if b, ok := c.selectedBranch(); ok && !b.Current {
			c.gitCheckout(b.Name)
		}
	case gitBtnBranchNewFrom:
		if b, ok := c.selectedBranch(); ok {
			c.openGitBranchForm(b.Name)
		}
	case gitBtnBranchMerge:
		if b, ok := c.selectedBranch(); ok && !b.Current {
			c.gitMergeBranch(b.Name)
		}
	case gitBtnBranchRebase:
		if b, ok := c.selectedBranch(); ok && !b.Current {
			c.gitRebaseBranch(b.Name)
		}
	case gitBtnBranchDelete:
		if b, ok := c.selectedBranch(); ok && !b.Current && !b.Remote {
			c.openGitDeleteBranchConfirm(b, mx, my+1)
		}
	}
}

// gitTileMouse handles clicks and the wheel inside the git tile.
func (c *Core) gitTileMouse(panel *terminalState, x, y, w, h int, m Mouse) {
	if m.Action == Press || m.Action == Context {
		c.FocusTerminal(panel.id)
	}
	contentRows := max(h-1, 0)
	headerRows := c.gitHeaderRows(contentRows)
	switch m.Action {
	case WheelUp:
		c.gitViewMove(-wheelStep)
	case WheelDown:
		c.gitViewMove(wheelStep)
	case Press:
		for _, btn := range c.git.buttons {
			if m.Y == btn.y && m.X >= btn.x && m.X < btn.x+btn.w {
				c.triggerGitButton(btn, m.X, m.Y)
				return
			}
		}
		if m.Y < y+headerRows {
			return
		}
		row := m.Y - (y + headerRows)
		listRows := max(contentRows-headerRows, 0)
		if row < 0 || row >= listRows {
			return
		}
		now := c.now()
		doubleClick := row == c.git.clickRow && now.Sub(c.git.clickAt) < multiClick
		c.git.clickRow, c.git.clickAt = row, now
		switch c.git.view.kind {
		case gitViewLog:
			index := c.git.view.top + row
			if index >= 0 && index < len(c.git.view.commits) {
				c.git.view.selected = index
				c.gitViewScroll()
				if doubleClick {
					commit := c.git.view.commits[index]
					c.git.req = &GitRequest{Kind: GitShow, Commit: commit.Hash}
					c.info("reading commit " + commit.Short)
				}
			}
		case gitViewBranches:
			index := c.git.branchTop + row
			if index >= 0 && index < len(c.git.branchRows) && !c.git.branchRows[index].header {
				c.git.branchSelected = index
				c.gitBranchScroll()
				if doubleClick {
					b := c.git.branchRows[index].branch
					if !b.Current {
						c.gitCheckout(b.Name)
					}
				}
			}
		}
	case Context:
		if m.Y < y+headerRows {
			return
		}
		row := m.Y - (y + headerRows)
		listRows := max(contentRows-headerRows, 0)
		if row < 0 || row >= listRows {
			return
		}
		switch c.git.view.kind {
		case gitViewBranches:
			index := c.git.branchTop + row
			if index >= 0 && index < len(c.git.branchRows) && !c.git.branchRows[index].header {
				c.git.branchSelected = index
				c.gitBranchScroll()
				c.openGitBranchContext(c.git.branchRows[index].branch, m.X, m.Y)
			}
		case gitViewLog:
			index := c.git.view.top + row
			if index >= 0 && index < len(c.git.view.commits) {
				c.git.view.selected = index
				c.gitViewScroll()
				c.openGitCommitContext(c.git.view.commits[index], m.X, m.Y)
			}
		}
	}
}

func (c *Core) drawGitButton(g *ui.Grid, x, y, limit int, label string, st ui.Style, action gitButtonAction) int {
	w := ui.TextWidth(label)
	if x+w > limit {
		return x
	}
	end := g.Text(x, y, limit, label, st)
	c.git.buttons = append(c.git.buttons, gitButtonHit{x: x, y: y, w: end - x, action: action})
	return end
}

// renderGitTile draws the toolbar, optional inline branch form / actions, and
// the log, branches or patch view inside the git panel's content rect. It runs
// on the render path and must not allocate in steady state.
func (c *Core) renderGitTile(g *ui.Grid, x, y, w, h int, focused bool) ui.Cursor {
	c.git.buttons = c.git.buttons[:0]
	cur := ui.Cursor{Shape: ui.CursorHidden}
	if h <= 0 || w <= 0 {
		return cur
	}
	th := &c.theme
	headerRows := c.gitHeaderRows(h)
	btnStyle := ui.Style{Fg: th.Status.Fg, Bg: th.Selection.Bg}
	limit := x + w

	if headerRows >= 1 {
		g.Fill(x, y, w, 1, ' ', th.Status)
		cx := x + 1
		if c.git.view.kind == gitViewShow && c.git.view.fromLog {
			cx = c.drawGitButton(g, cx, y, limit, " ←Back ", btnStyle, gitBtnBack) + 1
		}
		logSt := th.StatusDim
		if c.git.view.kind == gitViewLog {
			logSt = th.ModeNormal
		}
		cx = c.drawGitButton(g, cx, y, limit, " Log ", logSt, gitBtnLog) + 1
		brSt := th.StatusDim
		if c.git.view.kind == gitViewBranches {
			brSt = th.ModeNormal
		}
		cx = c.drawGitButton(g, cx, y, limit, " Branches ", brSt, gitBtnBranches)
		if cx+3 <= limit {
			cx = g.Text(cx, y, limit, " │ ", th.StatusDim)
		}
		cx = c.drawGitButton(g, cx, y, limit, " ↓Fetch ", btnStyle, gitBtnFetch) + 1
		cx = c.drawGitButton(g, cx, y, limit, " ↙Pull ", btnStyle, gitBtnPull) + 1
		cx = c.drawGitButton(g, cx, y, limit, " ↗Push ", btnStyle, gitBtnPush) + 1
		cx = c.drawGitButton(g, cx, y, limit, " +Branch ", btnStyle, gitBtnNewBranch) + 1
		cx = c.drawGitButton(g, cx, y, limit, " Commit ", btnStyle, gitBtnCommit) + 1
		cx = c.drawGitButton(g, cx, y, limit, " Stash ", btnStyle, gitBtnStash) + 1
		cx = c.drawGitButton(g, cx, y, limit, " Pop ", btnStyle, gitBtnStashPop) + 1
		c.drawGitButton(g, cx, y, limit, " ↻ ", btnStyle, gitBtnRefresh)
	}

	if headerRows >= 2 {
		barY := y + 1
		if c.git.branchForm.active {
			g.Fill(x, barY, w, 1, ' ', th.ChatInput)
			cx := g.Text(x+1, barY, limit, "New from ", th.StatusDim)
			baseLabel := c.git.branchForm.baseLabel
			if baseLabel == "" {
				baseLabel = " HEAD ▾ "
			}
			cx = c.drawGitButton(g, cx, barY, limit, baseLabel, th.ModeNormal, gitBtnFormBase)
			cx = g.Text(cx, barY, limit, " : ", th.StatusDim)

			inputEnd := limit - 1
			const rightW = 18 // " Create " (8) + " " (1) + " Cancel " (8) + " " (1)
			if limit-cx > rightW+4 {
				rx := limit - rightW
				rx = c.drawGitButton(g, rx, barY, limit, " Create ", th.ModeInsert, gitBtnFormCreate) + 1
				c.drawGitButton(g, rx, barY, limit, " Cancel ", th.Status, gitBtnFormCancel)
				inputEnd = limit - rightW - 1
			}
			if len(c.git.branchForm.name) == 0 {
				g.Text(cx, barY, inputEnd, "branch-name", th.StatusDim)
				if focused {
					cur = ui.Cursor{X: min(cx, max(inputEnd-1, x)), Y: barY, Shape: ui.CursorBar}
				}
			} else {
				nx := cx
				for _, r := range c.git.branchForm.name {
					if nx >= inputEnd {
						break
					}
					nx = g.SetRune(nx, barY, inputEnd, r, th.Text)
				}
				if focused {
					cur = ui.Cursor{X: min(nx, max(inputEnd-1, x)), Y: barY, Shape: ui.CursorBar}
				}
			}
		} else if c.git.view.kind == gitViewBranches {
			g.Fill(x, barY, w, 1, ' ', th.ChatInput)
			if b, ok := c.selectedBranch(); ok {
				cx := x + 1
				if !b.Current {
					cx = c.drawGitButton(g, cx, barY, limit, " Checkout ", th.ModeInsert, gitBtnBranchCheckout) + 1
				}
				cx = c.drawGitButton(g, cx, barY, limit, " +Branch from ", btnStyle, gitBtnBranchNewFrom) + 1
				if !b.Current {
					cx = c.drawGitButton(g, cx, barY, limit, " Merge ", btnStyle, gitBtnBranchMerge) + 1
					cx = c.drawGitButton(g, cx, barY, limit, " Rebase ", btnStyle, gitBtnBranchRebase) + 1
				}
				if !b.Current && !b.Remote {
					cx = c.drawGitButton(g, cx, barY, limit, " Delete ", th.Error, gitBtnBranchDelete) + 1
				}
				if nameW := ui.TextWidth(b.Name); cx+nameW+2 < limit {
					g.Text(limit-nameW-1, barY, limit-1, b.Name, th.StatusDim)
				}
			} else {
				g.Text(x+1, barY, limit, "no branches yet", th.StatusDim)
			}
		}
	}

	bodyY := y + headerRows
	bodyH := max(h-headerRows, 0)
	if bodyH == 0 {
		return cur
	}

	switch c.git.view.kind {
	case gitViewLog:
		for row := 0; row < bodyH; row++ {
			index := c.git.view.top + row
			if index >= len(c.git.view.lines) {
				break
			}
			st := th.Text
			if index == c.git.view.selected {
				st = th.Selection
				if focused && !c.git.branchForm.active {
					st.Attr |= ui.Reverse
				}
			}
			g.Fill(x, bodyY+row, w, 1, ' ', st)
			g.Text(x+2, bodyY+row, limit, c.git.view.lines[index], st)
		}
	case gitViewBranches:
		if len(c.git.branchRows) == 0 {
			g.Text(x+2, bodyY, limit, "no branches", th.StatusDim)
			return cur
		}
		for row := 0; row < bodyH; row++ {
			index := c.git.branchTop + row
			if index >= len(c.git.branchRows) {
				break
			}
			r := &c.git.branchRows[index]
			st := th.Text
			if r.header {
				st = th.StatusDim
				st.Attr |= ui.Bold
			} else if index == c.git.branchSelected {
				st = th.Selection
				if focused && !c.git.branchForm.active {
					st.Attr |= ui.Reverse
				}
			} else if r.branch.Current {
				st = th.GitAdded
				st.Attr |= ui.Bold
			}
			g.Fill(x, bodyY+row, w, 1, ' ', st)
			if r.header {
				g.Text(x+1, bodyY+row, limit, r.label, st)
			} else {
				g.Text(x+2, bodyY+row, limit, r.label, st)
			}
		}
	default:
		for row := 0; row < bodyH; row++ {
			index := c.git.view.top + row
			if index >= len(c.git.view.lines) {
				break
			}
			line := c.git.view.lines[index]
			st := th.Text
			switch {
			case strings.HasPrefix(line, "+"):
				st = th.GitAdded
			case strings.HasPrefix(line, "-"):
				st = th.GitDeleted
			case strings.HasPrefix(line, "@@"), strings.HasPrefix(line, "commit "):
				st = th.Syntax[4]
			}
			g.Text(x, bodyY+row, limit, line, st)
		}
	}
	return cur
}

// commitPanelID is the tile id of the commit tool window.
const commitPanelID = "commit"

// commitOpen reports whether the commit form is docked as a tile.
func (c *Core) commitOpen() bool { return c.terminalIndex(commitPanelID) >= 0 }

// commitFocused reports whether the commit tile has keyboard focus.
func (c *Core) commitFocused() bool { return c.terminal.id == commitPanelID }

// showCommitPanel docks the commit form as a tile.
func (c *Core) showCommitPanel(focus bool) {
	c.showPanel(terminalState{id: commitPanelID, title: "Commit", kind: panelCommit, status: c.commitStatusLine()})
	if !focus {
		c.FocusEditor()
	}
}

func (c *Core) commitStatusLine() string {
	if c.git.commit.busy {
		return " COMMIT · committing… "
	}
	if c.git.commit.amend {
		return " COMMIT · amend "
	}
	return " COMMIT "
}

// cancelCommit discards the draft and removes the tile.
func (c *Core) cancelCommit() {
	c.git.commit = commitState{}
	c.CloseTerminal(commitPanelID)
}

func (c *Core) openCommit(message string) {
	if c.git.root == "" {
		c.fail("not a git repository")
		return
	}
	c.requestGitRefresh()
	if message == "" {
		message = c.git.lastCommitMessage
	}
	c.git.commit = commitState{
		active:  true,
		message: []rune(message),
		focus:   0,
	}
	c.syncCommitFiles()
	c.showCommitPanel(true)
	if len(c.git.commit.files) == 0 {
		c.info("nothing to commit; edit a file first")
	}
}

func gitFileStatusKind(file git.FileStatus) projectGitStatus {
	switch {
	case file.Conflicted || file.Worktree == 'D' || file.Index == 'D':
		return projectGitDeleted
	case file.Ignored:
		return projectGitIgnored
	case file.Untracked || file.Index == 'A':
		return projectGitAdded
	default:
		return projectGitModified
	}
}

// syncCommitFiles refreshes the checklist while keeping inclusions the user
// already toggled. Tracked changes and staged additions come first and start
// checked; untracked files are grouped in a separate Untracked section below
// and start unchecked until explicitly selected or staged.
func (c *Core) syncCommitFiles() {
	included := make(map[string]bool, len(c.git.commit.files))
	for _, f := range c.git.commit.files {
		included[f.path] = f.included
	}
	selectedPath := ""
	if c.git.commit.selected >= 0 && c.git.commit.selected < len(c.git.commit.rows) {
		if fi := c.git.commit.rows[c.git.commit.selected].file; fi >= 0 && fi < len(c.git.commit.files) {
			selectedPath = c.git.commit.files[fi].path
		}
	}
	var tracked, untracked []commitFile
	for _, f := range c.git.status {
		if f.Ignored {
			continue
		}
		include := !f.Untracked
		if value, ok := included[f.Path]; ok {
			include = value
		}
		entry := commitFile{
			path:      f.Path,
			included:  include,
			status:    f.Label(),
			gitStatus: gitFileStatusKind(f),
			untracked: f.Untracked,
			staged:    f.Staged,
			unstaged:  f.Unstaged,
			deleted:   f.Worktree == 'D' || f.Index == 'D',
		}
		if f.Untracked {
			untracked = append(untracked, entry)
		} else {
			tracked = append(tracked, entry)
		}
	}
	files := c.git.commit.files[:0]
	files = append(files, tracked...)
	files = append(files, untracked...)
	c.git.commit.files = files

	rows := c.git.commit.rows[:0]
	if len(tracked) > 0 {
		rows = append(rows, commitRow{
			header: true,
			label:  fmt.Sprintf("Changes (%d)", len(tracked)),
			file:   -1,
		})
		for i := range tracked {
			rows = append(rows, commitRow{file: i})
		}
	}
	if len(untracked) > 0 {
		rows = append(rows, commitRow{
			header:    true,
			untracked: true,
			label:     fmt.Sprintf("Untracked (%d)", len(untracked)),
			file:      -1,
		})
		base := len(tracked)
		for i := range untracked {
			rows = append(rows, commitRow{file: base + i})
		}
	}
	c.git.commit.rows = rows

	if selectedPath != "" {
		for i, r := range rows {
			if !r.header && r.file >= 0 && files[r.file].path == selectedPath {
				c.git.commit.selected = i
				break
			}
		}
	}
	c.ensureCommitSelection()
	c.git.commit.top = min(c.git.commit.top, max(len(rows)-1, 0))
}

func (c *Core) ensureCommitSelection() {
	if len(c.git.commit.rows) == 0 {
		c.git.commit.selected = 0
		c.git.commit.top = 0
		return
	}
	if c.git.commit.selected < 0 || c.git.commit.selected >= len(c.git.commit.rows) || c.git.commit.rows[c.git.commit.selected].header {
		for i, r := range c.git.commit.rows {
			if !r.header {
				c.git.commit.selected = i
				break
			}
		}
	}
	c.commitScroll()
}

func (c *Core) commitKey(key string) {
	if c.git.commit.busy && key != "<Esc>" {
		return
	}
	switch key {
	case "<Esc>", "<C-c>":
		c.cancelCommit()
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
	n := len(c.git.commit.rows)
	if n == 0 || delta == 0 {
		return
	}
	step := 1
	if delta < 0 {
		step = -1
		delta = -delta
	}
	cur := c.git.commit.selected
	for range delta {
		next := cur + step
		for next >= 0 && next < n && c.git.commit.rows[next].header {
			next += step
		}
		if next < 0 || next >= n {
			break
		}
		cur = next
	}
	c.git.commit.selected = cur
	c.commitScroll()
}

func (c *Core) commitScroll() {
	rows := c.commitListRows()
	if c.git.commit.selected < c.git.commit.top {
		c.git.commit.top = c.git.commit.selected
	}
	if c.git.commit.selected >= c.git.commit.top+rows {
		c.git.commit.top = c.git.commit.selected - rows + 1
	}
	if c.git.commit.top == 1 && len(c.git.commit.rows) > 0 && c.git.commit.rows[0].header && c.git.commit.selected == 1 {
		c.git.commit.top = 0
	}
}

func (c *Core) commitToggle() {
	if c.git.commit.selected < 0 || c.git.commit.selected >= len(c.git.commit.rows) {
		return
	}
	r := c.git.commit.rows[c.git.commit.selected]
	if r.header || r.file < 0 || r.file >= len(c.git.commit.files) {
		return
	}
	f := &c.git.commit.files[r.file]
	f.included = !f.included
}

func (c *Core) commitToggleGroup(untracked bool) {
	all := false
	for _, f := range c.git.commit.files {
		if f.untracked == untracked && !f.included {
			all = true
			break
		}
	}
	for i := range c.git.commit.files {
		if c.git.commit.files[i].untracked == untracked {
			c.git.commit.files[i].included = all
		}
	}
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
	c.git.pendingCommitMessage = message
	c.git.req = &GitRequest{
		Kind: GitCommit, Message: message, Paths: paths, Amend: c.git.commit.amend,
	}
}

// CommitSucceeded closes the commit window after the session committed.
func (c *Core) CommitSucceeded(hash string) {
	if c.git.pendingCommitMessage != "" {
		c.git.lastCommitMessage = c.git.pendingCommitMessage
		c.git.pendingCommitMessage = ""
	} else if msg := strings.TrimSpace(string(c.git.commit.message)); msg != "" {
		c.git.lastCommitMessage = msg
	}
	c.git.commit = commitState{}
	c.CloseTerminal(commitPanelID)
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
	c.git.pendingCommitMessage = ""
	if err == nil {
		c.git.commit.err = ""
		return
	}
	c.git.commit.err = err.Error()
	c.fail("commit: " + err.Error())
}

func (c *Core) commitListRows() int {
	if index := c.terminalIndex(commitPanelID); index >= 0 {
		_, _, _, height := c.terminalRect(index)
		return max((max(height-1, 1)-3)*2/3, 1)
	}
	return max((c.h-7)*2/3, 1)
}

// renderCommitTile draws the commit form inside the tile's content rect; h
// counts the rows above the panel's status bar.
func (c *Core) renderCommitTile(g *ui.Grid, x, y, w, h int, focused bool) ui.Cursor {
	if h < 3 || w < 6 {
		return ui.Cursor{Shape: ui.CursorHidden}
	}
	th := &c.theme
	listRows := min(c.commitListRows(), max(h-3, 1))
	if len(c.git.commit.files) == 0 {
		empty := "no changed files"
		if c.git.commit.amend {
			empty = "no changed files — amend the last commit"
		}
		g.Text(x+1, y, x+w, empty, th.StatusDim)
	}
	for row := 0; row < listRows; row++ {
		index := c.git.commit.top + row
		if index >= len(c.git.commit.rows) {
			break
		}
		r := &c.git.commit.rows[index]
		if r.header {
			st := th.StatusDim
			st.Attr |= ui.Bold
			g.Fill(x, y+row, w, 1, ' ', st)
			g.Text(x+1, y+row, x+w-1, r.label, st)
			continue
		}
		if r.file < 0 || r.file >= len(c.git.commit.files) {
			continue
		}
		f := &c.git.commit.files[r.file]
		st := c.gitStatusStyle(f.gitStatus)
		if index == c.git.commit.selected && c.git.commit.focus == 0 {
			st.Bg = th.Selection.Bg
			if focused {
				st.Attr |= ui.Reverse
			}
		}
		g.Fill(x, y+row, w, 1, ' ', st)
		box := "[ ]"
		if f.included {
			box = "[x]"
		}
		cx := g.Text(x+2, y+row, x+w-1, box, st)
		cx = g.Text(cx+1, y+row, x+w-1, f.status, st)
		g.Text(cx+2, y+row, x+w-1, f.path, st)
	}

	messageTop := y + listRows
	g.Fill(x, messageTop, w, 1, ' ', th.StatusDim)
	g.Text(x+1, messageTop, x+w, "Message (Tab to edit, Enter for a new line)", th.StatusDim)
	messageRows := max(h-listRows-2, 1)
	for row := 0; row < messageRows; row++ {
		g.Text(x+1, messageTop+1+row, x+w-1, "│", th.StatusDim)
	}
	lineNo, col := 0, 0
	for _, r := range c.git.commit.message {
		if r == '\n' {
			lineNo++
			col = 0
			continue
		}
		if lineNo < messageRows {
			g.SetRune(x+3+col, messageTop+1+lineNo, x+w-1, r, th.Text)
		}
		col += ui.RuneWidth(r)
	}
	cursor := ui.Cursor{Shape: ui.CursorHidden}
	if focused && c.git.commit.focus == 1 {
		cursor = ui.Cursor{X: min(x+3+col, x+w-2), Y: messageTop + 1 + min(lineNo, messageRows-1), Shape: ui.CursorBar}
	}

	footer := y + h - 1
	c.git.commit.hints = c.git.commit.hints[:0]
	if c.git.commit.busy {
		g.Text(x+1, footer, x+w, "committing…", th.Status)
	} else if c.git.commit.err != "" {
		g.Text(x+1, footer, x+w, c.git.commit.err, th.Error)
	} else {
		cx := x + 1
		limit := x + w
		for i, hint := range commitFooterHints {
			if i > 0 {
				cx = g.Text(cx, footer, limit, " · ", th.StatusDim)
			}
			start := cx
			cx = g.Text(cx, footer, limit, hint.label, th.StatusDim)
			if cx > start {
				c.git.commit.hints = append(c.git.commit.hints, commitHintHit{
					x: start, y: footer, w: cx - start, action: hint.action,
				})
			}
		}
	}
	return cursor
}

const (
	commitHintCommit = iota + 1
	commitHintAmend
	commitHintCancel
)

var commitFooterHints = []struct {
	label  string
	action int
}{
	{label: "Ctrl-s commits", action: commitHintCommit},
	{label: "Ctrl-a amends", action: commitHintAmend},
	{label: "Esc cancels", action: commitHintCancel},
}

const (
	commitMenuStage = iota + 1
	commitMenuUnstage
	commitMenuToggleInclude
	commitMenuOpen
	commitMenuDiff
)

func (c *Core) openCommitFileContext(f commitFile, x, y int) {
	title := " " + filepath.Base(f.path) + " "
	var items []paletteItem
	if f.untracked || f.unstaged {
		items = append(items, paletteItem{label: "Stage (git add)", path: f.path, action: commitMenuStage})
	}
	if f.staged {
		items = append(items, paletteItem{label: "Unstage (git reset)", path: f.path, action: commitMenuUnstage})
	}
	if f.included {
		items = append(items, paletteItem{label: "Exclude from commit", path: f.path, action: commitMenuToggleInclude})
	} else {
		items = append(items, paletteItem{label: "Include in commit", path: f.path, action: commitMenuToggleInclude})
	}
	if !f.deleted {
		items = append(items, paletteItem{label: "Open file", path: f.path, action: commitMenuOpen})
	}
	if !f.untracked {
		items = append(items, paletteItem{label: "Show diff", path: f.path, action: commitMenuDiff})
	}
	width := max(28, ui.TextWidth(title)+2, ui.TextWidth(f.path)+2)
	for _, it := range items {
		width = max(width, ui.TextWidth(it.label)+2)
	}
	width = min(width, max(c.w-2, 16))
	c.palette = paletteState{
		kind:   paletteCommitFile,
		title:  title,
		detail: f.path,
		x:      x,
		y:      y,
		width:  width,
	}
	c.palette.all = append(c.palette.all, items...)
	c.palette.items = append(c.palette.items, c.palette.all...)
}

func (c *Core) commitFileByPath(rel string) *commitFile {
	for i := range c.git.commit.files {
		if c.git.commit.files[i].path == rel {
			return &c.git.commit.files[i]
		}
	}
	return nil
}

func (c *Core) openCommitFile(f commitFile) {
	if c.git.root == "" {
		return
	}
	abs := filepath.Join(c.git.root, filepath.FromSlash(f.path))
	if f.untracked {
		if err := c.Open(abs); err != nil {
			c.fail(err.Error())
			return
		}
		c.FocusEditor()
		return
	}
	staged := f.staged && !f.unstaged
	c.openGitDiff(staged, abs)
}

func (c *Core) commitFileContextAction(item paletteItem) {
	if item.path == "" || c.git.root == "" {
		return
	}
	abs := filepath.Join(c.git.root, filepath.FromSlash(item.path))
	switch item.action {
	case commitMenuStage:
		if f := c.commitFileByPath(item.path); f != nil {
			f.included = true
		}
		c.git.req = &GitRequest{Kind: GitStageFile, Path: abs}
		c.info("staging " + item.path)
	case commitMenuUnstage:
		if f := c.commitFileByPath(item.path); f != nil {
			f.included = false
		}
		c.git.req = &GitRequest{Kind: GitUnstageFile, Path: abs}
		c.info("unstaging " + item.path)
	case commitMenuToggleInclude:
		if f := c.commitFileByPath(item.path); f != nil {
			f.included = !f.included
		}
	case commitMenuOpen:
		if err := c.Open(abs); err != nil {
			c.fail(err.Error())
			return
		}
		c.FocusEditor()
	case commitMenuDiff:
		if f := c.commitFileByPath(item.path); f != nil {
			c.openCommitFile(*f)
		}
	}
}

// commitTileMouse handles clicks and the wheel inside the commit tile.
func (c *Core) commitTileMouse(panel *terminalState, x, y, w, h int, m Mouse) {
	if m.Action == Press || m.Action == Context {
		c.FocusTerminal(panel.id)
	}
	switch m.Action {
	case WheelUp:
		c.git.commit.top = max(c.git.commit.top-wheelStep, 0)
	case WheelDown:
		c.git.commit.top = min(c.git.commit.top+wheelStep, max(len(c.git.commit.rows)-1, 0))
	case Context:
		if c.git.commit.busy {
			return
		}
		row := m.Y - y
		contentRows := max(h-1, 0)
		listRows := min(c.commitListRows(), max(contentRows-3, 1))
		index := c.git.commit.top + row
		if row >= 0 && row < listRows && index >= 0 && index < len(c.git.commit.rows) {
			r := c.git.commit.rows[index]
			if !r.header && r.file >= 0 && r.file < len(c.git.commit.files) {
				c.git.commit.focus = 0
				c.git.commit.selected = index
				c.openCommitFileContext(c.git.commit.files[r.file], m.X, m.Y)
			}
		}
	case Press:
		for _, hint := range c.git.commit.hints {
			if m.Y == hint.y && m.X >= hint.x && m.X < hint.x+hint.w {
				switch hint.action {
				case commitHintCommit:
					c.startCommit()
				case commitHintAmend:
					if !c.git.commit.busy {
						c.git.commit.amend = !c.git.commit.amend
					}
				case commitHintCancel:
					c.cancelCommit()
				}
				return
			}
		}
		row := m.Y - y
		contentRows := max(h-1, 0)
		listRows := min(c.commitListRows(), max(contentRows-3, 1))
		index := c.git.commit.top + row
		if row >= 0 && row < listRows && index >= 0 && index < len(c.git.commit.rows) {
			c.git.commit.focus = 0
			r := c.git.commit.rows[index]
			if r.header {
				c.commitToggleGroup(r.untracked)
			} else {
				c.git.commit.selected = index
				f := c.git.commit.files[r.file]
				pathX := x + 8 + ui.TextWidth(f.status)
				if m.X >= pathX {
					c.openCommitFile(f)
				} else {
					c.commitToggle()
				}
			}
		} else if row >= listRows && row < contentRows {
			c.git.commit.focus = 1
		}
	}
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

// agentMarkGlyph returns the gutter sign for a zero-based line changed by an
// agent, drawn in its own column so it stays distinct from git signs.
func (c *Core) agentMarkGlyph(line int) (rune, ui.Style) {
	switch c.agentMarkAt(line) {
	case agentMarkAdded:
		return '+', c.theme.AgentAdded
	case agentMarkModified:
		return '~', c.theme.AgentModified
	case agentMarkDeleted:
		return '-', c.theme.AgentDeleted
	}
	return 0, ui.Style{}
}
