package core

import (
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/DmitriiTrifonov/ezh/internal/ui"
)

type paletteKind uint8

const (
	paletteSearch paletteKind = iota + 1
	paletteActions
	paletteContext
	paletteLocations
	paletteCodeActions
	paletteHelp
	paletteGitStatus
	paletteGitBranches
	paletteGitBase
	paletteGitBranch
	paletteGitDeleteBranch
	paletteGitCommit
	paletteCommitFile
	paletteAgentChanges
	paletteAgents
	paletteProject
	paletteProjectDelete
	paletteTest
	paletteTestList
	paletteToolStrip
)

// paletteActionMerge marks a conflicted file in the git status palette.
const paletteActionMerge = 1

type paletteItem struct {
	label   string
	path    string
	command string
	detail  string
	line    int
	col     int
	action  int
}

type scoredPaletteItem struct {
	item  paletteItem
	score int
}

type paletteState struct {
	kind     paletteKind
	title    string
	detail   string
	query    []rune
	all      []paletteItem
	items    []paletteItem
	selected int
	top      int
	x, y     int
	width    int
}

var editorActions = []paletteItem{
	{label: "Search Everywhere", command: "search", detail: "Space Space"},
	{label: "Find Action", command: "actions", detail: "Space a"},
	{label: "Help", command: "help", detail: ":help"},
	{label: "Quick Reference", command: "shortcuts", detail: "F1 · Space ?"},
	{label: "Save File", command: "write", detail: "Ctrl-s"},
	{label: "Toggle Project", command: "project", detail: "Space e · Space 1"},
	{label: "Reveal in Project", command: "project reveal", detail: ":project reveal"},
	{label: "Toggle Structure", command: "tile structure", detail: "Space 2"},
	{label: "Settings: Breadcrumbs On", command: "set breadcrumbs", detail: "editor.breadcrumbs"},
	{label: "Settings: Breadcrumbs Off", command: "set nobreadcrumbs", detail: "editor.breadcrumbs"},
	{label: "Split Editor Right", command: "vsplit", detail: ":vsplit [file]"},
	{label: "Next Tab", command: "tabnext", detail: "gt · :tabnext"},
	{label: "Previous Tab", command: "tabprev", detail: "gT · :tabprev"},
	{label: "Close Tab", command: "tabclose", detail: ":tabclose"},
	{label: "Close Other Editors", command: "only", detail: ":only"},
	{label: "List Buffers", command: "buffers", detail: ":buffers"},
	{label: "Go to Definition", command: "definition", detail: "Space d"},
	{label: "Find References", command: "references", detail: "Space r"},
	{label: "Show Hover", command: "hover", detail: "K"},
	{label: "Rename Symbol", command: "rename ", detail: "Space n"},
	{label: "Code Actions", command: "codeaction", detail: "Space c"},
	{label: "Format Document", command: "format", detail: "Space f"},
	{label: "Problems", command: "problems", detail: "Space p · Space 3"},
	{label: "Toggle Markdown Preview", command: "preview", detail: "Space m"},
	{label: "Complete Symbol", command: "complete", detail: "Ctrl-Space"},
	{label: "Settings: Line Numbers On", command: "set number", detail: "editor.line_numbers"},
	{label: "Settings: Line Numbers Off", command: "set nonumber", detail: "editor.line_numbers"},
	{label: "Settings: Soft Wrap On (Word)", command: "set wrap=word", detail: "editor.wrap_mode"},
	{label: "Settings: Soft Wrap On (Char)", command: "set wrap=char", detail: "editor.wrap_mode"},
	{label: "Settings: Soft Wrap Off", command: "set nowrap", detail: "editor.wrap"},
	{label: "Settings: Break Indent On", command: "set breakindent", detail: "editor.break_indent"},
	{label: "Settings: Break Indent Off", command: "set nobreakindent", detail: "editor.break_indent"},
	{label: "Settings: Use Vim Keys", command: "keys vim", detail: "editor.keys"},
	{label: "Settings: Use Select Keys", command: "keys select", detail: "editor.keys"},
	{label: "Settings: Free Mouse Scrolling", command: "set scroll=free", detail: "editor.mouse_scroll"},
	{label: "Settings: Cursor Mouse Scrolling", command: "set scroll=cursor", detail: "editor.mouse_scroll"},
	{label: "Git Status", command: "git status", detail: "Space g t"},
	{label: "Git Diff", command: "git diff", detail: "Space g d"},
	{label: "Git Log", command: "git log", detail: "Space g l · Space 4"},
	{label: "Git Commit", command: "git commit", detail: "Space g c · Space 5"},
	{label: "Git Stage File", command: "git stage", detail: "Space g f"},
	{label: "Git Unstage File", command: "git unstage", detail: "Space g u"},
	{label: "Git Blame", command: "git blame", detail: "Space g b"},
	{label: "Git Branches", command: "git branch", detail: ":git branch"},
	{label: "Git Fetch", command: "git fetch", detail: ":git fetch"},
	{label: "Git Pull", command: "git pull", detail: ":git pull"},
	{label: "Git Push", command: "git push", detail: ":git push"},
	{label: "Git Stash", command: "git stash", detail: ":git stash"},
	{label: "Git Stash Pop", command: "git stash pop", detail: ":git stash pop"},
	{label: "Git Merge Conflicts", command: "git merge", detail: "Space g m"},
	{label: "Database: Show Tile", command: "tile db", detail: ":tile db · Space 8"},
	{label: "Database: Schema", command: "db schema", detail: ":db schema"},
	{label: "Database: History", command: "db history", detail: ":db history"},
	{label: "Database: Connection Help", command: "db help", detail: ":db help"},
	{label: "Debug: Start or Continue", command: "debug start", detail: "F5"},
	{label: "Debug: Stop", command: "debug stop", detail: "Shift-F5"},
	{label: "Debug: Step Over", command: "debug over", detail: "F10"},
	{label: "Debug: Step Into", command: "debug into", detail: "F11"},
	{label: "Debug: Step Out", command: "debug out", detail: "Shift-F11"},
	{label: "Debug: Toggle Breakpoint", command: "break", detail: "F9"},
	{label: "Debug: List Breakpoints", command: "debug breakpoints", detail: ":debug breakpoints"},
	{label: "Debug: Show Panel", command: "debug panel", detail: "Space b · Space 6"},
	{label: "Debug: Program Output", command: "debug output", detail: ":debug output"},
	{label: "Test: Run Test at Cursor", command: "test run", detail: ":test"},
	{label: "Test: Copy Command for Terminal", command: "test copy", detail: ":test copy"},
	{label: "Test: Rerun Last Test", command: "test rerun", detail: ":test rerun"},
	{label: "Test: List Tests in File", command: "test list", detail: ":test list"},
	{label: "Test: Show Output Panel", command: "test panel", detail: ":tile test · Space 7"},
	{label: "Test: Stop Running Test", command: "test stop", detail: ":test stop"},
	{label: "Run Shell Command", command: "shell ", detail: ":shell <cmd>"},
	{label: "Update ezh", command: "update", detail: "latest GitHub release"},
	{label: "Update ezh via Go", command: "update go", detail: "go install @latest"},
	{label: "Run Agent", command: "agent run", detail: "agents.default"},
	{label: "List Agents", command: "agent list", detail: "Space i · Space 9"},
	{label: "List Plugin Commands", command: "plugins", detail: ":plugins"},
	{label: "Detach Client", command: "detach", detail: "Ctrl-q d"},
}

const maxProjectFiles = 20000

func (c *Core) openSearch() {
	c.palette = paletteState{kind: paletteSearch, width: 64}
	if c.project.root == "" {
		c.initProject()
	}
	c.palette.all = make([]paletteItem, 0, 1024)
	_ = filepath.WalkDir(c.project.root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if entry.IsDir() {
			if path != c.project.root && entry.Name() == ".git" {
				return filepath.SkipDir
			}
			return nil
		}
		if len(c.palette.all) >= maxProjectFiles {
			return fs.SkipAll
		}
		rel, err := filepath.Rel(c.project.root, path)
		if err == nil {
			c.palette.all = append(c.palette.all, paletteItem{label: rel, path: path, detail: "file"})
		}
		return nil
	})
	c.palette.all = append(c.palette.all, editorActions...)
	c.palette.all = append(c.palette.all, c.pluginActions()...)
	c.filterPalette()
}

func (c *Core) openActions() {
	c.palette = paletteState{kind: paletteActions, width: 64}
	c.palette.all = append(c.palette.all, editorActions...)
	c.palette.all = append(c.palette.all, c.pluginActions()...)
	c.filterPalette()
}

func (c *Core) openContext(x, y int) {
	c.palette = paletteState{kind: paletteContext, x: x, y: y, width: 30}
	commands := []string{"write", "vsplit", "tabclose", "search", "actions", "project", "project reveal", "definition", "references", "codeaction", "rename ", "format", "problems", "git status", "git diff", "git log", "git commit", "git merge"}
	for _, command := range commands {
		for _, action := range editorActions {
			if action.command == command {
				c.palette.all = append(c.palette.all, action)
				break
			}
		}
	}
	c.palette.items = append(c.palette.items, c.palette.all...)
}

func (c *Core) filterPalette() {
	c.palette.items = c.palette.items[:0]
	query := strings.ToLower(string(c.palette.query))
	if query == "" {
		c.palette.items = append(c.palette.items, c.palette.all...)
		c.palette.selected = 0
		c.palette.top = 0
		return
	}
	scored := make([]scoredPaletteItem, 0, len(c.palette.all))
	for _, item := range c.palette.all {
		candidate := item.label
		if c.palette.kind == paletteHelp {
			candidate += " " + item.detail
		}
		if score, ok := fuzzyScore(query, candidate); ok {
			scored = append(scored, scoredPaletteItem{item: item, score: score})
		}
	}
	sort.SliceStable(scored, func(i, j int) bool {
		if scored[i].score != scored[j].score {
			return scored[i].score < scored[j].score
		}
		return len(scored[i].item.label) < len(scored[j].item.label)
	})
	for _, item := range scored {
		c.palette.items = append(c.palette.items, item.item)
	}
	c.palette.selected = 0
	c.palette.top = 0
}

func fuzzyScore(query, candidate string) (int, bool) {
	runes := []rune(strings.ToLower(candidate))
	score, position := len(runes), 0
	for _, wanted := range query {
		found := -1
		for i := position; i < len(runes); i++ {
			if runes[i] == wanted {
				found = i
				break
			}
		}
		if found < 0 {
			return 0, false
		}
		if found == position {
			score -= 4
		} else {
			score += 8
		}
		score += found / 8
		position = found + 1
	}
	return score, true
}

func (c *Core) paletteKey(key string) {
	switch key {
	case "<Esc>", "<C-c>":
		c.palette.kind = 0
	case "<CR>":
		c.paletteActivate()
	case "<Up>", "<C-p>":
		c.paletteMove(-1)
	case "<Down>", "<C-n>", "<Tab>":
		c.paletteMove(1)
	case "<PgUp>":
		c.paletteMove(-8)
	case "<PgDn>":
		c.paletteMove(8)
	case "<BS>":
		if len(c.palette.query) > 0 {
			c.palette.query = c.palette.query[:len(c.palette.query)-1]
			c.filterPalette()
		} else {
			c.palette.kind = 0
		}
	case "<C-u>":
		c.palette.query = c.palette.query[:0]
		c.filterPalette()
	default:
		if !c.paletteAcceptsQuery() {
			switch key {
			case "j":
				c.paletteMove(1)
			case "k":
				c.paletteMove(-1)
			case "q":
				c.palette.kind = 0
			}
			return
		}
		if r := keyText(key); r != 0 && r != '\n' {
			c.palette.query = append(c.palette.query, r)
			c.filterPalette()
		}
	}
}

func (c *Core) paletteAcceptsQuery() bool {
	switch c.palette.kind {
	case 0, paletteContext, paletteAgents, paletteToolStrip, paletteProject, paletteProjectDelete, paletteTest, paletteGitBranch, paletteGitDeleteBranch, paletteGitCommit, paletteCommitFile:
		return false
	}
	return true
}

func (c *Core) paletteMove(delta int) {
	if len(c.palette.items) == 0 {
		return
	}
	c.palette.selected = min(max(c.palette.selected+delta, 0), len(c.palette.items)-1)
	rows := c.paletteRows()
	if c.palette.selected < c.palette.top {
		c.palette.top = c.palette.selected
	}
	if c.palette.selected >= c.palette.top+rows {
		c.palette.top = c.palette.selected - rows + 1
	}
}

func (c *Core) paletteRows() int {
	_, _, _, height := c.paletteRect()
	if c.palette.kind == paletteHelp {
		return max(height-3, 1)
	}
	return max(height-2, 1)
}

func (c *Core) paletteActivate() {
	if c.palette.selected < 0 || c.palette.selected >= len(c.palette.items) {
		return
	}
	item := c.palette.items[c.palette.selected]
	kind := c.palette.kind
	c.palette.kind = 0
	switch kind {
	case paletteLocations:
		if item.path == "" {
			return
		}
		if err := c.RevealPath(item.path, item.line, max(item.col, 1)); err != nil {
			c.fail(err.Error())
		}
		return
	case paletteGitStatus:
		if item.path == "" {
			return
		}
		if _, err := os.Stat(item.path); err != nil {
			c.info("deleted file: " + item.label)
			return
		}
		if err := c.Open(item.path); err != nil {
			c.fail(err.Error())
			return
		}
		if item.action == paletteActionMerge {
			c.openMerge()
		}
		return
	case paletteGitBase:
		c.setBranchFormBase(item.label)
		if c.gitOpen() {
			c.FocusTerminal(gitPanelID)
		}
		return
	case paletteGitBranch, paletteGitDeleteBranch:
		c.gitBranchContextAction(item)
		return
	case paletteGitCommit:
		c.gitCommitContextAction(item)
		return
	case paletteCommitFile:
		c.commitFileContextAction(item)
		return
	case paletteAgentChanges:
		if err := c.openChangesetFile(item.command, item.path); err != nil {
			c.fail(err.Error())
		}
		return
	case paletteAgents:
		c.agentMenuActivate(item)
		return
	case paletteToolStrip:
		c.toolStripContextAction(item)
		return
	case paletteProject:
		c.projectContextAction(item)
		return
	case paletteProjectDelete:
		if item.action == projectActionConfirmDelete {
			c.deleteProjectPath(item.path)
		}
		return
	case paletteTest:
		c.testContextAction(item)
		return
	case paletteTestList:
		c.testListActivate(item)
		return
	case paletteCodeActions:
		if item.action >= 0 && item.action < len(c.lsp.actions) {
			c.lsp.generation++
			c.queueLSP(LSPRequest{
				Kind: LSPApplyAction, Path: c.doc.Path, Text: c.text().String(),
				Version: c.doc.buf.Version(), Offset: c.primary().Head,
				ActionIndex: item.action, Generation: c.lsp.generation,
			})
			c.info("applying " + c.lsp.actions[item.action].Title)
		}
		return
	case paletteHelp:
		return
	}
	if item.path != "" {
		if err := c.Open(item.path); err != nil {
			c.fail(err.Error())
		}
		return
	}
	if strings.HasSuffix(item.command, " ") {
		c.inCmd, c.cmd = true, append(c.cmd[:0], []rune(item.command)...)
		return
	}
	c.exec(item.command)
}

func (c *Core) paletteMouse(m Mouse) bool {
	if c.palette.kind == 0 {
		return false
	}
	x, y, width, height := c.paletteRect()
	outside := m.X < x || m.X >= x+width || m.Y < y || m.Y >= y+height
	if outside {
		if m.Action == Press {
			c.palette.kind = 0
			return true
		}
		if m.Action == Context {
			c.palette.kind = 0
			return false
		}
	}
	switch m.Action {
	case WheelUp:
		c.palette.top = max(c.palette.top-wheelStep, 0)
	case WheelDown:
		c.palette.top = min(c.palette.top+wheelStep, max(len(c.palette.items)-1, 0))
	case Press:
		index := c.palette.top + m.Y - y - 2
		if m.Y >= y+2 && index >= 0 && index < len(c.palette.items) {
			c.palette.selected = index
			c.paletteActivate()
		}
	}
	return true
}

func (c *Core) paletteRect() (int, int, int, int) {
	width := min(c.palette.width, max(c.w-4, 1))
	height := min(11, c.h)
	x, y := (c.w-width)/2, 1
	switch c.palette.kind {
	case paletteContext, paletteAgents, paletteToolStrip, paletteProject, paletteProjectDelete, paletteTest, paletteGitBranch, paletteGitDeleteBranch, paletteGitCommit, paletteCommitFile:
		height = min(len(c.palette.items)+2, c.h)
		if c.palette.x > 0 || c.palette.y > 0 {
			x = min(c.palette.x, max(c.w-width, 0))
			y = min(c.palette.y, max(c.h-height, 0))
		}
	case paletteGitBase:
		height = min(max(len(c.palette.items)+2, 3), min(12, c.h))
		if c.palette.x > 0 || c.palette.y > 0 {
			x = min(c.palette.x, max(c.w-width, 0))
			y = min(c.palette.y, max(c.h-height, 0))
		}
	case paletteHelp:
		height = min(len(c.palette.all)+2, max(c.h-2, 3))
		y = 1
	}
	return x, y, width, height
}

func (c *Core) renderPalette(g *ui.Grid, cur ui.Cursor) ui.Cursor {
	x, y, width, height := c.paletteRect()
	th := &c.theme
	g.Fill(x, y, width, height, ' ', th.Status)
	title := " Search Everywhere "
	prompt := "> "
	switch c.palette.kind {
	case paletteActions:
		title = " Find Action "
	case paletteContext, paletteAgents, paletteToolStrip, paletteProject, paletteProjectDelete, paletteTest, paletteGitBranch, paletteGitDeleteBranch, paletteGitCommit, paletteCommitFile:
		title = " Actions "
		prompt = ""
	case paletteTestList:
		title = " Tests "
	case paletteLocations:
		title = " Locations "
	case paletteCodeActions:
		title = " Code Actions "
	case paletteHelp:
		title = " Quick Reference "
	case paletteGitStatus:
		title = " Git Status "
	case paletteGitBranches:
		title = " Branches "
	case paletteGitBase:
		title = " New branch from "
	case paletteAgentChanges:
		title = " Agent changes "
	}
	if c.palette.title != "" {
		title = c.palette.title
	}
	g.Fill(x, y, width, 1, ' ', th.ModeNormal)
	g.Text(x, y, x+width, title, th.ModeNormal)
	qx := x + 1
	if !c.paletteAcceptsQuery() && c.palette.detail != "" {
		g.Text(x+1, y+1, x+width-1, c.palette.detail, th.StatusDim)
	} else {
		qx = g.Text(x+1, y+1, x+width, prompt, th.Status)
		for _, r := range c.palette.query {
			qx = g.SetRune(qx, y+1, x+width, r, th.Text)
		}
	}
	rows := c.paletteRows()
	for row := 0; row < rows; row++ {
		index := c.palette.top + row
		if index >= len(c.palette.items) {
			break
		}
		item := &c.palette.items[index]
		st := th.Status
		if index == c.palette.selected {
			st = th.Selection
			st.Attr |= ui.Reverse
		}
		g.Fill(x, y+2+row, width, 1, ' ', st)
		end := g.Text(x+1, y+2+row, x+width-1, item.label, st)
		if item.detail != "" && width-end+x > len(item.detail)+2 {
			g.Text(x+width-len(item.detail)-1, y+2+row, x+width-1, item.detail, th.StatusDim)
		}
	}
	if c.palette.kind == paletteHelp {
		g.Text(x+1, y+height-1, x+width-1, "Enter/Esc close · type to filter · :help opens the manual", th.StatusDim)
	}
	if c.palette.kind == paletteGitStatus {
		g.Text(x+1, y+height-1, x+width-1, "Enter opens the file (conflicts open the merge view) · Space g s/r stages or reverts a hunk", th.StatusDim)
	}
	if c.palette.kind == paletteContext || c.palette.kind == paletteAgents || c.palette.kind == paletteToolStrip || c.palette.kind == paletteTest || c.palette.kind == paletteProject || c.palette.kind == paletteProjectDelete || c.palette.kind == paletteGitBranch || c.palette.kind == paletteGitDeleteBranch || c.palette.kind == paletteGitCommit || c.palette.kind == paletteCommitFile {
		return ui.Cursor{Shape: ui.CursorHidden}
	}
	return ui.Cursor{X: min(qx, x+width-1), Y: y + 1, Shape: ui.CursorBar}
}
