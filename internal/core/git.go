package core

import (
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/DmitriiTrifonov/ezh/internal/edit"
	"github.com/DmitriiTrifonov/ezh/internal/git"
	"github.com/DmitriiTrifonov/ezh/internal/vim"
)

// GitRequestKind is an asynchronous operation the session runs through the
// git CLI. The core only records requests; it never starts a process.
type GitRequestKind uint8

const (
	GitRefresh GitRequestKind = iota + 1
	GitBlame
	GitStageHunk
	GitRevertHunk
	GitStageFile
	GitUnstageFile
	GitRestoreFile
	GitCommit
	GitLog
	GitShow
	GitDiff
	GitCheckout
	GitCreateBranch
	GitDeleteBranch
	GitFetch
	GitPull
	GitPush
	GitMergeBranch
	GitRebaseBranch
	GitStash
	GitStashPop
	GitWorktree
	GitBranches
	GitDiffFiles  // compare two files on disk (Paths[0], Paths[1]); no repo needed
	GitDiffRefs   // compare git refs RefA → RefB (empty RefB means the worktree)
	GitDiffBuffer // compare the recorded buffer text (OldText) with the file on disk
)

// GitRequest is one git operation for the session's git worker.
type GitRequest struct {
	Kind    GitRequestKind
	Path    string // absolute path for file operations
	Line    int    // 1-based, for blame
	Hunk    git.Hunk
	Message string
	Paths   []string // repository-relative paths for a commit
	Amend   bool
	Commit  string
	Branch  string
	Base    string // optional start point for GitCreateBranch (main, origin/main, …)
	Dir     string
	Create  bool
	Force   bool // force branch delete (-D)
	Staged  bool
	WantLog bool   // also refresh log commits during GitRefresh
	LogPath string // optional file path filter when refreshing log
	OldText string // buffer text for GitDiffBuffer
	RefA    string // first ref for GitDiffRefs
	RefB    string // second ref for GitDiffRefs (empty means the worktree)
}

type gitMark uint8

const (
	gitMarkNone gitMark = iota
	gitMarkAdded
	gitMarkModified
	gitMarkDeleted
)

type commitFile struct {
	path      string // repository-relative
	included  bool
	status    string
	gitStatus projectGitStatus
	untracked bool
	staged    bool
	unstaged  bool
	deleted   bool
}

type commitRow struct {
	header    bool
	untracked bool   // true for the Untracked section header
	label     string // pre-formatted section header so rendering never allocates
	file      int    // index into commitState.files, or -1 for header
}

type commitHintHit struct {
	x, y, w int
	action  int
}

type commitState struct {
	active   bool
	files    []commitFile
	rows     []commitRow
	selected int // index into rows
	top      int // index into rows
	focus    int // 0 files, 1 message
	message  []rune
	amend    bool
	busy     bool
	err      string
	hints    []commitHintHit
}

type gitViewKind uint8

const (
	gitViewNone gitViewKind = iota
	gitViewLog
	gitViewBranches
	gitViewShow
)

type gitBranchRow struct {
	header bool
	label  string
	branch git.Branch
}

type gitBranchForm struct {
	active    bool
	base      string
	baseLabel string // pre-formatted " <base> ▾ " so rendering never allocates
	name      []rune
}

type gitButtonAction uint8

const (
	gitBtnLog gitButtonAction = iota + 1
	gitBtnBranches
	gitBtnBack
	gitBtnFetch
	gitBtnPull
	gitBtnPush
	gitBtnNewBranch
	gitBtnCommit
	gitBtnStash
	gitBtnStashPop
	gitBtnRefresh
	gitBtnFormBase
	gitBtnFormCreate
	gitBtnFormCancel
	gitBtnBranchCheckout
	gitBtnBranchNewFrom
	gitBtnBranchMerge
	gitBtnBranchRebase
	gitBtnBranchDelete
)

type gitButtonHit struct {
	x, y, w int
	action  gitButtonAction
}

type gitViewState struct {
	kind     gitViewKind
	title    string
	logPath  string
	lines    []string
	commits  []git.Commit
	selected int
	top      int
	fromLog  bool
	logLines []string
	logTop   int
	logSel   int
}

type gitState struct {
	root                 string
	summary              string
	branch               string
	upstream             string
	ahead                int
	behind               int
	status               []git.FileStatus
	byPath               map[string]git.FileStatus // keyed by absolute path
	diffPath             string
	headHunks            []git.Hunk
	workHunks            []git.Hunk
	marks                []gitMark
	marksPath            string
	blamePath            string
	blameLine            int // 1-based line the text belongs to
	blameText            string
	showBlame            bool
	signs                bool // the active file is inside the repository
	commit               commitState
	lastCommitMessage    string
	pendingCommitMessage string
	view                 gitViewState
	branches             []git.Branch
	branchRows           []gitBranchRow
	branchSelected       int
	branchTop            int
	openBranchPalette    bool
	branchForm           gitBranchForm
	buttons              []gitButtonHit
	busy                 string
	tileStatus           string
	clickRow             int
	clickAt              time.Time
	menuBranch           git.Branch
	menuCommit           git.Commit
	req                  *GitRequest
}

// SetGitRepo tells the core which worktree it is editing. The session calls
// it once the git CLI reports a repository root.
func (c *Core) SetGitRepo(root string) {
	if resolved, err := filepath.EvalSymlinks(root); err == nil {
		root = resolved
	}
	if c.git.root == root {
		return
	}
	c.git.root = root
	c.git.summary = ""
	c.git.status = c.git.status[:0]
	c.git.byPath = nil
	c.project.statuses = nil
	c.git.diffPath = ""
	c.git.headHunks = nil
	c.git.workHunks = nil
	c.git.marks = nil
	c.git.marksPath = ""
	c.git.blamePath = ""
	c.git.blameLine = 0
	c.git.blameText = ""
	c.git.branches = nil
	c.git.branchRows = nil
	c.git.branchForm = gitBranchForm{}
	c.git.lastCommitMessage = ""
	c.git.pendingCommitMessage = ""
	c.git.busy = ""
	c.git.showBlame = root != ""
	c.updateGitTileStatus()
	c.updateGitSigns()
	c.requestGitRefresh()
}

// GitRoot is the worktree root, or "" outside git.
func (c *Core) GitRoot() string { return c.git.root }

// TakeGitRequest returns the pending git operation, if any.
func (c *Core) TakeGitRequest() (GitRequest, bool) {
	if c.git.req == nil {
		return GitRequest{}, false
	}
	req := *c.git.req
	c.git.req = nil
	return req, true
}

// RefreshGit asks the session to reload status and the active file's diff.
func (c *Core) RefreshGit() {
	c.requestGitRefresh()
	c.requestGitBlame()
}

// RequestGitRefresh does the same for an explicit path, such as a file an
// agent just staged through the Core API.
func (c *Core) RequestGitRefresh(path string) {
	if path == "" || path == c.doc.Path {
		c.RefreshGit()
		return
	}
	if c.git.root == "" || !c.gitContains(path) {
		return
	}
	c.git.req = &GitRequest{Kind: GitRefresh, Path: path}
}

func (c *Core) requestGitRefresh() {
	if c.git.root == "" {
		return
	}
	req := GitRequest{
		Kind:    GitRefresh,
		WantLog: c.gitOpen() && c.git.view.kind == gitViewLog,
		LogPath: c.git.view.logPath,
	}
	if c.doc.Path != "" && c.gitContains(c.doc.Path) {
		req.Path = c.doc.Path
		req.Line = edit.LineOf(c.text(), c.primary().Head) + 1
	}
	c.git.req = &req
}

func (c *Core) requestGitBlame() {
	if c.git.root == "" || !c.git.showBlame || c.doc.Path == "" || !c.gitContains(c.doc.Path) {
		c.git.blameText = ""
		return
	}
	if c.git.req != nil {
		return // one request at a time; the next key asks again
	}
	line := edit.LineOf(c.text(), c.primary().Head) + 1
	if c.doc.Path == c.git.blamePath && line == c.git.blameLine {
		return
	}
	c.git.blamePath, c.git.blameLine, c.git.blameText = c.doc.Path, line, ""
	c.git.req = &GitRequest{Kind: GitBlame, Path: c.doc.Path, Line: line}
}

// gitDocChanged drops per-buffer git state and refreshes it for the new
// active document.
func (c *Core) gitDocChanged() {
	c.merge = mergeState{}
	c.git.diffPath = ""
	c.git.headHunks = nil
	c.git.workHunks = nil
	c.git.marks = nil
	c.git.marksPath = ""
	c.git.blamePath = ""
	c.git.blameLine = 0
	c.git.blameText = ""
	c.updateGitSigns()
	if c.git.root == "" {
		return
	}
	c.requestGitRefresh()
}

func (c *Core) gitContains(path string) bool {
	_, ok := c.gitRelative(path)
	return ok
}

func (c *Core) gitRelative(path string) (string, bool) {
	if c.git.root == "" || path == "" {
		return "", false
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", false
	}
	if resolved, err := filepath.EvalSymlinks(abs); err == nil {
		abs = resolved
	} else if resolved, err := filepath.EvalSymlinks(filepath.Dir(abs)); err == nil {
		abs = filepath.Join(resolved, filepath.Base(abs))
	}
	rel, err := filepath.Rel(c.git.root, abs)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", false
	}
	return filepath.ToSlash(rel), true
}

func (c *Core) gitAbsolute(rel string) string {
	return filepath.Join(c.git.root, filepath.FromSlash(rel))
}

// SetGitStatus replaces the branch and worktree state.
func (c *Core) SetGitStatus(st git.Status) {
	c.git.branch = st.Branch
	c.git.upstream = st.Upstream
	c.git.ahead = st.Ahead
	c.git.behind = st.Behind
	c.git.summary = st.StatusText()
	c.git.status = append(c.git.status[:0], st.Files...)
	if c.git.byPath == nil {
		c.git.byPath = make(map[string]git.FileStatus, len(st.Files))
	} else {
		clear(c.git.byPath)
	}
	for _, f := range st.Files {
		c.git.byPath[c.gitAbsolute(f.Path)] = f
	}
	c.updateProjectGitStatus()
	c.updateGitTileStatus()
	if c.git.commit.active {
		c.syncCommitFiles()
	}
}

// SetGitDiff replaces the hunks used for gutter marks and hunk actions. head
// is worktree-vs-HEAD; worktree is worktree-vs-index, the unit that can be
// staged or reverted.
func (c *Core) SetGitDiff(path string, head, worktree []git.Hunk) {
	if path != c.doc.Path {
		return
	}
	c.git.diffPath = path
	c.git.headHunks = head
	c.git.workHunks = worktree
	c.buildGitMarks()
}

// SetGitBlame shows one line's blame when it still belongs to the requested
// position.
func (c *Core) SetGitBlame(path string, line int, b git.Blame) {
	if path != c.doc.Path || line != c.git.blameLine {
		return
	}
	if b.Commit == "" && b.Author == "" && b.Summary == "" {
		c.git.blameText = ""
		return
	}
	c.git.blameText = formatBlame(b, c.now())
}

func formatBlame(b git.Blame, now time.Time) string {
	author := b.Author
	if author == "" {
		author = "unknown"
	}
	if b.Uncommitted {
		return "you · uncommitted"
	}
	when := "just now"
	if !b.Time.IsZero() {
		when = humanAge(now.Sub(b.Time))
	}
	summary := b.Summary
	if len([]rune(summary)) > 48 {
		summary = string([]rune(summary)[:47]) + "…"
	}
	if summary == "" {
		return author + ", " + when
	}
	return author + ", " + when + " · " + summary
}

func humanAge(d time.Duration) string {
	switch {
	case d < time.Minute:
		return "now"
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	case d < 30*24*time.Hour:
		return fmt.Sprintf("%dd ago", int(d.Hours()/24))
	case d < 365*24*time.Hour:
		return fmt.Sprintf("%dmo ago", int(d.Hours()/(24*30)))
	default:
		return fmt.Sprintf("%dy ago", int(d.Hours()/(24*365)))
	}
}

// buildGitMarks maps worktree-vs-HEAD hunks to one sign per line.
func (c *Core) buildGitMarks() {
	c.git.marksPath = c.doc.Path
	lines := edit.LastLine(c.text()) + 1
	if cap(c.git.marks) < lines {
		c.git.marks = make([]gitMark, lines)
	} else {
		c.git.marks = c.git.marks[:lines]
		clear(c.git.marks)
	}
	if f, ok := c.git.byPath[c.doc.Path]; ok && f.Untracked {
		for i := range c.git.marks {
			c.git.marks[i] = gitMarkAdded
		}
		return
	}
	for _, hunk := range c.git.headHunks {
		if hunk.NewLines == 0 {
			line := min(max(hunk.NewStart, 1), lines)
			if c.git.marks[line-1] == gitMarkAdded {
				c.git.marks[line-1] = gitMarkModified
			} else {
				c.git.marks[line-1] = gitMarkDeleted
			}
			continue
		}
		line := hunk.NewStart
		for _, l := range hunk.Lines {
			switch l.Kind {
			case ' ':
				line++
			case '+':
				if line >= 1 && line <= lines {
					if c.git.marks[line-1] == gitMarkDeleted {
						c.git.marks[line-1] = gitMarkModified
					} else {
						c.git.marks[line-1] = gitMarkAdded
					}
				}
				line++
			case '-':
				if line >= 1 && line <= lines {
					if c.git.marks[line-1] == gitMarkAdded {
						c.git.marks[line-1] = gitMarkModified
					} else if c.git.marks[line-1] == gitMarkNone {
						c.git.marks[line-1] = gitMarkDeleted
					}
				}
			}
		}
	}
}

func (c *Core) gitMarkAt(line int) gitMark {
	if c.git.marksPath != c.doc.Path || line < 0 || line >= len(c.git.marks) {
		return gitMarkNone
	}
	return c.git.marks[line]
}

func (c *Core) gitSigns() bool { return c.git.signs }

func (c *Core) updateGitSigns() {
	c.git.signs = c.git.root != "" && c.doc.Path != "" && c.gitContains(c.doc.Path)
}

func (c *Core) gitStatusText() string { return c.git.summary }

// GitFile is a changed file as shown in status, palette and the commit
// window. Path is repository-relative.
type GitFile struct {
	Path       string
	OldPath    string
	Status     string
	Staged     bool
	Unstaged   bool
	Untracked  bool
	Conflicted bool
}

// GitStatus returns the last status the session loaded.
func (c *Core) GitStatus() (branch string, files []GitFile) {
	files = make([]GitFile, len(c.git.status))
	for i, f := range c.git.status {
		files[i] = GitFile{
			Path: f.Path, OldPath: f.OldPath, Status: f.Label(),
			Staged: f.Staged, Unstaged: f.Unstaged,
			Untracked: f.Untracked, Conflicted: f.Conflicted,
		}
	}
	return c.git.branch, files
}

// jumpHunk moves the cursor to the next (delta=1) or previous (-1) changed
// line in the active file.
func (c *Core) jumpHunk(delta int) {
	if len(c.git.headHunks) == 0 || c.git.diffPath != c.doc.Path {
		c.info("no git changes in this file")
		return
	}
	s := c.text()
	lines := edit.LastLine(s) + 1
	cur := edit.LineOf(s, c.primary().Head) + 1
	target := 0
	if delta > 0 {
		for _, h := range c.git.headHunks {
			start := hunkStart(h)
			if start > cur {
				target = start
				break
			}
		}
	} else {
		for i := len(c.git.headHunks) - 1; i >= 0; i-- {
			start := hunkStart(c.git.headHunks[i])
			if start < cur {
				target = start
				break
			}
		}
	}
	if target == 0 {
		c.info("no more hunks in this direction")
		return
	}
	target = min(max(target, 1), lines)
	c.doc.ed.SetSels([]edit.Range{edit.Cursor(edit.GotoLine(s, target-1))})
	if c.km.Mode() != vim.Insert {
		c.doc.ed.ClampNormal()
	}
	c.follow()
	c.info(fmt.Sprintf("hunk at line %d", target))
}

// hunkStart is the first changed new-side line of a hunk, not the first
// context line.
func hunkStart(h git.Hunk) int {
	line := max(h.NewStart, 1)
	for _, l := range h.Lines {
		switch l.Kind {
		case ' ':
			line++
		case '+', '-':
			return line
		}
	}
	return line
}

func (c *Core) hunkAt(hunks []git.Hunk, line int) (git.Hunk, bool) {
	for _, hunk := range hunks {
		newLine := hunk.NewStart
		if hunk.NewLines == 0 && line+1 == hunk.NewStart {
			return hunk, true
		}
		for _, l := range hunk.Lines {
			switch l.Kind {
			case ' ':
				newLine++
			case '+':
				if newLine == line+1 {
					return hunk, true
				}
				newLine++
			case '-':
				if newLine == line+1 {
					return hunk, true
				}
			}
		}
	}
	return git.Hunk{}, false
}

func (c *Core) stageHunk() {
	line := edit.LineOf(c.text(), c.primary().Head)
	hunk, ok := c.hunkAt(c.git.workHunks, line)
	if !ok || c.doc.Path == "" {
		c.info("nothing to stage at this line")
		return
	}
	c.git.req = &GitRequest{Kind: GitStageHunk, Path: c.doc.Path, Hunk: hunk}
	c.info("staging hunk")
}

func (c *Core) revertHunk() {
	line := edit.LineOf(c.text(), c.primary().Head)
	hunk, ok := c.hunkAt(c.git.workHunks, line)
	if !ok || c.doc.Path == "" {
		c.info("nothing to revert at this line")
		return
	}
	c.git.req = &GitRequest{Kind: GitRevertHunk, Path: c.doc.Path, Hunk: hunk}
	c.info("reverting hunk")
}

func (c *Core) stageActiveFile() {
	if c.doc.Path == "" || !c.gitContains(c.doc.Path) {
		c.info("the file is not in the git repository")
		return
	}
	c.git.req = &GitRequest{Kind: GitStageFile, Path: c.doc.Path}
	c.info("staging " + c.doc.short())
}

func (c *Core) unstageActiveFile() {
	if c.doc.Path == "" || !c.gitContains(c.doc.Path) {
		c.info("the file is not in the git repository")
		return
	}
	c.git.req = &GitRequest{Kind: GitUnstageFile, Path: c.doc.Path}
	c.info("unstaging " + c.doc.short())
}

func (c *Core) toggleGitBlame() {
	c.git.showBlame = !c.git.showBlame
	c.git.blameText = ""
	c.git.blamePath, c.git.blameLine = "", 0
	if c.git.showBlame {
		c.requestGitBlame()
	}
	if c.git.showBlame {
		c.info("inline blame on")
	} else {
		c.info("inline blame off")
	}
}

func (c *Core) gitKey(key string) {
	if c.git.root == "" {
		c.fail("not a git repository")
		return
	}
	switch key {
	case "s", "S", "ы", "Ы":
		c.stageHunk()
	case "r", "R", "к", "К":
		c.revertHunk()
	case "f", "F", "а", "А":
		c.stageActiveFile()
	case "u", "U", "г", "Г":
		c.unstageActiveFile()
	case "c", "C", "с", "С":
		c.openCommit("")
	case "l", "L", "д", "Д":
		c.openGitLog("")
	case "d", "D", "в", "В":
		c.openGitDiff(false, "")
	case "b", "B", "и", "И":
		c.toggleGitBlame()
	case "t", "T", "е", "Е":
		c.openGitStatus()
	case "m", "M", "ь", "Ь":
		c.openMerge()
	default:
		c.fail("unknown git key " + key + " (s stage · r revert · f/u file · d diff · c commit · l log · b blame · t status · m merge)")
	}
}

// gitCommand parses :git. It also keeps the human-facing status view.
func (c *Core) gitCommand(arg string) {
	if c.git.root == "" {
		c.fail("not a git repository")
		return
	}
	fields := strings.Fields(arg)
	if len(fields) == 0 {
		c.openGitStatus()
		return
	}
	sub := fields[0]
	rest := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(arg), sub))
	switch sub {
	case "status", "st":
		if rest != "" {
			c.fail("usage: :git status")
			return
		}
		c.openGitStatus()
	case "refresh", "reload":
		c.requestGitRefresh()
		c.requestGitBlame()
		c.info("refreshing git status")
	case "diff":
		staged := false
		if strings.HasPrefix(rest, "--staged") || strings.HasPrefix(rest, "--cached") {
			staged = true
			rest = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(rest), "--staged"))
			rest = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(rest), "--cached"))
		}
		path := rest
		if path != "" && !filepath.IsAbs(path) {
			path = c.gitAbsolute(path)
		}
		c.openGitDiff(staged, path)
	case "stage":
		if rest == "" || rest == "." {
			c.stageActiveFile()
			return
		}
		path := rest
		if !filepath.IsAbs(path) {
			path = c.gitAbsolute(path)
		}
		if !c.gitContains(path) {
			c.fail("not in the git repository")
			return
		}
		c.git.req = &GitRequest{Kind: GitStageFile, Path: path}
		c.info("staging " + rest)
	case "unstage":
		if rest == "" || rest == "." {
			c.unstageActiveFile()
			return
		}
		path := rest
		if !filepath.IsAbs(path) {
			path = c.gitAbsolute(path)
		}
		if !c.gitContains(path) {
			c.fail("not in the git repository")
			return
		}
		c.git.req = &GitRequest{Kind: GitUnstageFile, Path: path}
		c.info("unstaging " + rest)
	case "revert":
		c.revertHunk()
	case "restore", "discard":
		if c.doc.Path == "" {
			c.fail("no file")
			return
		}
		c.git.req = &GitRequest{Kind: GitRestoreFile, Path: c.doc.Path}
		c.info("discarding worktree changes in " + c.doc.short())
	case "commit":
		msg := strings.TrimSpace(rest)
		amend := false
		if msg == "--amend" || strings.HasPrefix(msg, "--amend ") {
			amend = true
			msg = strings.TrimSpace(strings.TrimPrefix(msg, "--amend"))
		}
		if strings.HasPrefix(msg, "-m ") {
			msg = strings.TrimSpace(msg[3:])
		} else if msg == "-m" {
			msg = ""
		}
		c.openCommit(msg)
		if amend {
			c.git.commit.amend = true
		}
	case "log":
		path := rest
		if path != "" && !filepath.IsAbs(path) {
			path = c.gitAbsolute(path)
		}
		c.openGitLog(path)
	case "blame":
		c.toggleGitBlame()
	case "fetch":
		c.gitFetch()
	case "pull":
		c.gitPull()
	case "push":
		c.gitPush()
	case "merge":
		if rest != "" {
			c.gitMergeBranch(rest)
			return
		}
		c.openMerge()
	case "resolve", "conflicts":
		c.openMerge()
	case "rebase":
		if rest == "" {
			c.fail("usage: :git rebase <branch>")
			return
		}
		c.gitRebaseBranch(rest)
	case "branch", "branches":
		if rest == "" {
			c.openGitBranches()
			return
		}
		bargs := strings.Fields(rest)
		if (bargs[0] == "-d" || bargs[0] == "-D") && len(bargs) == 2 {
			c.gitDeleteBranch(bargs[1], bargs[0] == "-D")
			return
		}
		if len(bargs) > 2 {
			c.fail("usage: :git branch [<name> [base] | -d <name> | -D <name>]")
			return
		}
		base := ""
		if len(bargs) == 2 {
			base = bargs[1]
		}
		c.gitCreateBranch(bargs[0], base)
	case "checkout", "switch":
		if rest == "" {
			c.fail("usage: :git checkout <branch>")
			return
		}
		c.gitCheckout(rest)
	case "stash":
		if rest == "pop" {
			c.gitStashPop()
			return
		}
		c.gitStash(rest)
	case "worktree":
		args := strings.Fields(rest)
		if len(args) < 1 {
			c.fail("usage: :git worktree add <path> [branch]")
			return
		}
		if args[0] != "add" || len(args) < 2 {
			c.fail("usage: :git worktree add <path> [branch]")
			return
		}
		req := &GitRequest{Kind: GitWorktree, Dir: args[1]}
		if len(args) > 2 {
			req.Branch = args[2]
			req.Create = true
		}
		c.git.req = req
		c.info("creating worktree " + args[1])
	default:
		c.fail("unknown git command :git " + sub)
	}
}
