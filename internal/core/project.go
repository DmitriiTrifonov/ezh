package core

import (
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/DmitriiTrifonov/ezh/internal/ui"
)

type projectEntry struct {
	path     string
	name     string
	depth    int
	dir      bool
	expanded bool
}

type projectState struct {
	root     string
	entries  []projectEntry
	expanded map[string]bool
	selected int
	top      int
}

const projectPanelID = "project"

// projectOpen reports whether the project tree is docked as a tile.
func (c *Core) projectOpen() bool { return c.terminalIndex(projectPanelID) >= 0 }

// projectFocused reports whether the project tile has keyboard focus.
func (c *Core) projectFocused() bool { return c.terminal.id == projectPanelID }

func (c *Core) initProject() {
	root := ""
	if c.doc.Path != "" {
		root = filepath.Dir(c.doc.Path)
	} else if wd, err := os.Getwd(); err == nil {
		root = wd
	}
	c.project.root = projectRoot(root)
}

func projectRoot(start string) string {
	root := filepath.Clean(start)
	for dir := root; ; dir = filepath.Dir(dir) {
		for _, marker := range []string{".git", "go.mod", "Cargo.toml", "package.json"} {
			if _, err := os.Stat(filepath.Join(dir, marker)); err == nil {
				return dir
			}
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return root
		}
	}
}

func (c *Core) toggleProject() {
	if c.projectOpen() {
		if c.projectFocused() {
			c.collapseTerminal(projectPanelID)
		} else {
			c.FocusTerminal(projectPanelID)
		}
		return
	}
	c.showProjectPanel()
}

// showProjectPanel opens the project tree as a tile.
func (c *Core) showProjectPanel() {
	if c.project.root == "" {
		c.initProject()
	}
	if c.project.expanded == nil {
		c.project.expanded = map[string]bool{c.project.root: true}
	}
	c.showPanel(terminalState{id: projectPanelID, title: "Project", status: " PROJECT ", kind: panelProject})
	c.refreshProject()
}

func (c *Core) refreshProject() {
	c.project.entries = c.project.entries[:0]
	if c.project.root == "" {
		return
	}
	c.appendProjectDir(c.project.root, 0)
	if len(c.project.entries) == 0 {
		c.project.selected = 0
		c.project.top = 0
		return
	}
	c.project.selected = min(max(c.project.selected, 0), len(c.project.entries)-1)
	c.project.top = min(max(c.project.top, 0), max(len(c.project.entries)-c.projectRows(), 0))
}

const projectEntryLimit = 10000

func (c *Core) appendProjectDir(path string, depth int) {
	entries, err := os.ReadDir(path)
	if err != nil {
		if path == c.project.root {
			c.fail("project: " + err.Error())
		}
		return
	}
	sort.SliceStable(entries, func(i, j int) bool {
		if entries[i].IsDir() != entries[j].IsDir() {
			return entries[i].IsDir()
		}
		return strings.ToLower(entries[i].Name()) < strings.ToLower(entries[j].Name())
	})
	for _, entry := range entries {
		if len(c.project.entries) >= projectEntryLimit {
			return
		}
		if entry.Name() == ".git" && entry.IsDir() {
			continue
		}
		path := filepath.Join(path, entry.Name())
		isDir := entry.IsDir()
		expanded := isDir && c.project.expanded[path]
		c.project.entries = append(c.project.entries, projectEntry{
			path: path, name: entry.Name(), depth: depth, dir: isDir, expanded: expanded,
		})
		if expanded {
			c.appendProjectDir(path, depth+1)
		}
	}
}

func (c *Core) projectKey(key string) {
	switch key {
	case "<Esc>", "<F10>":
		c.FocusEditor()
	case "j", "<Down>":
		c.projectMove(1)
	case "k", "<Up>":
		c.projectMove(-1)
	case "<PgDn>":
		c.projectMove(c.projectRows())
	case "<PgUp>":
		c.projectMove(-c.projectRows())
	case "<CR>", "l":
		c.projectActivate()
	case "h":
		c.projectCollapse()
	case "q":
		c.collapseTerminal(projectPanelID)
	}
}

// projectRows is the number of tree rows visible in the project tile.
func (c *Core) projectRows() int {
	if index := c.terminalIndex(projectPanelID); index >= 0 {
		_, _, _, h := c.terminalRect(index)
		return max(h-1, 1)
	}
	return max(c.textRows(), 1)
}

func (c *Core) projectMove(delta int) {
	if len(c.project.entries) == 0 {
		return
	}
	c.project.selected = min(max(c.project.selected+delta, 0), len(c.project.entries)-1)
	rows := c.projectRows()
	if c.project.selected < c.project.top {
		c.project.top = c.project.selected
	}
	if c.project.selected >= c.project.top+rows {
		c.project.top = c.project.selected - rows + 1
	}
}

func (c *Core) projectActivate() {
	if c.project.selected < 0 || c.project.selected >= len(c.project.entries) {
		return
	}
	entry := &c.project.entries[c.project.selected]
	if entry.dir {
		c.project.expanded[entry.path] = !c.project.expanded[entry.path]
		c.refreshProject()
		return
	}
	if err := c.Open(entry.path); err != nil {
		c.fail(err.Error())
		return
	}
	c.FocusEditor()
}

func (c *Core) projectCollapse() {
	if c.project.selected < 0 || c.project.selected >= len(c.project.entries) {
		return
	}
	entry := c.project.entries[c.project.selected]
	if entry.dir && entry.expanded {
		c.project.expanded[entry.path] = false
		c.refreshProject()
		return
	}
	parent := filepath.Dir(entry.path)
	for i := c.project.selected - 1; i >= 0; i-- {
		if c.project.entries[i].path == parent {
			c.project.selected = i
			return
		}
	}
}

// editorX is the editor content's offset inside the editor area. Both the
// project tree and the debugger are tiles now, so only a split moves it.
func (c *Core) editorX() int {
	if c.splitValid() {
		x, _ := c.activeEditorRect()
		return x
	}
	return 0
}

func (c *Core) editorWidth() int {
	if c.splitValid() {
		_, width := c.activeEditorRect()
		return max(width, 1)
	}
	_, _, width, _ := c.editorArea()
	return max(width, 1)
}

// renderProjectTile draws the tree inside a project panel's content rectangle.
func (c *Core) renderProjectTile(g *ui.Grid, x, y, w, h int, focused bool) {
	th := &c.theme
	for row := 0; row < h; row++ {
		index := c.project.top + row
		if index >= len(c.project.entries) {
			break
		}
		entry := &c.project.entries[index]
		st := th.Text
		if index == c.project.selected {
			st = th.Selection
			if focused {
				st.Attr |= ui.Reverse
			}
		}
		g.Fill(x, y+row, w, 1, ' ', st)
		cx := x + 1
		for range entry.depth {
			cx = g.Text(cx, y+row, x+w, "  ", st)
		}
		if entry.dir {
			marker := "▸ "
			if entry.expanded {
				marker = "▾ "
			}
			cx = g.Text(cx, y+row, x+w, marker, st)
		} else {
			cx = g.Text(cx, y+row, x+w, "  ", st)
		}
		g.Text(cx, y+row, x+w, entry.name, st)
	}
}

// projectTileMouse handles clicks and the wheel inside the project tile.
func (c *Core) projectTileMouse(panel *terminalState, x, y, w, h int, m Mouse) {
	if m.Action == Press || m.Action == Context {
		c.FocusTerminal(panel.id)
	}
	switch m.Action {
	case WheelUp:
		c.project.top = max(c.project.top-wheelStep, 0)
	case WheelDown:
		c.project.top = min(c.project.top+wheelStep, max(len(c.project.entries)-1, 0))
	case Press:
		row := m.Y - y
		index := c.project.top + row
		if row >= 0 && row < max(h-1, 0) && index >= 0 && index < len(c.project.entries) {
			c.project.selected = index
			c.projectActivate()
		}
	}
}

func (c *Core) leaderKey(key string) {
	switch key {
	case " ", "<Space>":
		c.openSearch()
	case "a", "A", "ф", "Ф":
		c.openActions()
	case "e", "E", "у", "У":
		c.toggleProject()
	case "b", "B", "и", "И":
		c.toggleDebugPanel()
	case "i", "I", "ш", "Ш":
		if !c.FocusNextTerminal() {
			c.agentCommand("list")
		}
	case "g", "G", "п", "П":
		c.gitPrefix = true
		c.info("git: s stage · r revert · f/u file · d diff · c commit · l log · b blame · t status")
	case "d", "D", "в", "В":
		c.definition()
	case "h", "H", "р", "Р":
		c.hover()
	case "r", "R", "к", "К":
		c.references()
	case "n", "N", "т", "Т":
		c.inCmd, c.cmd = true, append(c.cmd[:0], []rune("rename ")...)
	case "c", "C", "с", "С":
		c.codeAction()
	case "f", "F", "а", "А":
		c.formatBuffer()
	case "p", "P", "з", "З":
		c.openProblems()
	case "o", "O", "щ", "Щ":
		c.documentSymbols()
	case "s", "S", "ы", "Ы":
		c.inCmd, c.cmd = true, append(c.cmd[:0], []rune("symbols ")...)
	case "?", "/":
		c.openQuickHelp()
	default:
		c.fail("unknown leader key " + key)
	}
}
