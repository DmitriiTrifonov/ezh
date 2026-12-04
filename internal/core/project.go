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
	visible  bool
	focused  bool
	root     string
	entries  []projectEntry
	expanded map[string]bool
	selected int
	top      int
	width    int
}

func (c *Core) initProject() {
	root := ""
	if c.doc.Path != "" {
		root = filepath.Dir(c.doc.Path)
	} else if wd, err := os.Getwd(); err == nil {
		root = wd
	}
	c.project.root = projectRoot(root)
	c.project.width = 24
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
	if c.debug.visible {
		c.debug.visible = false
		c.debug.focused = false
	}
	if c.project.visible && c.project.focused {
		c.project.visible = false
		c.project.focused = false
		return
	}
	if c.project.root == "" {
		c.initProject()
	}
	c.project.visible = true
	c.project.focused = true
	if c.project.expanded == nil {
		c.project.expanded = map[string]bool{c.project.root: true}
	}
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
		return
	}
	c.project.selected = min(max(c.project.selected, 0), len(c.project.entries)-1)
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
		c.project.focused = false
	case "j", "<Down>":
		c.projectMove(1)
	case "k", "<Up>":
		c.projectMove(-1)
	case "<PgDn>":
		c.projectMove(c.textRows())
	case "<PgUp>":
		c.projectMove(-c.textRows())
	case "<CR>", "l":
		c.projectActivate()
	case "h":
		c.projectCollapse()
	case "q":
		c.project.visible = false
		c.project.focused = false
	}
}

func (c *Core) projectMove(delta int) {
	if len(c.project.entries) == 0 {
		return
	}
	c.project.selected = min(max(c.project.selected+delta, 0), len(c.project.entries)-1)
	_, _, _, height := c.editorArea()
	rows := max(height-3, 1)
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
	c.project.focused = false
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

func (c *Core) projectWidth() int {
	if !c.project.visible {
		return 0
	}
	_, _, width, _ := c.editorArea()
	return min(c.project.width, max(width-12, 0))
}

// debugWidth is the width of the debug sidebar while it is visible.
func (c *Core) debugWidth() int {
	if !c.debug.visible {
		return 0
	}
	_, _, width, _ := c.editorArea()
	return min(c.debug.width, max(width-12, 0))
}

// sidebarWidth is the single left column occupied by either the project tree
// or the debugger. They never share the slot.
func (c *Core) sidebarWidth() int {
	if width := c.debugWidth(); width > 0 {
		return width
	}
	return c.projectWidth()
}

func (c *Core) projectEditorX() int {
	if width := c.sidebarWidth(); width > 0 {
		return width + 1
	}
	return 0
}

func (c *Core) editorX() int {
	if c.splitValid() {
		x, _ := c.activeEditorRect()
		return x
	}
	return c.projectEditorX()
}

func (c *Core) editorWidth() int {
	if c.splitValid() {
		_, width := c.activeEditorRect()
		return max(width, 1)
	}
	_, _, width, _ := c.editorArea()
	return max(width-c.editorX(), 1)
}

func (c *Core) renderProject(g *ui.Grid) {
	width := c.projectWidth()
	if width == 0 {
		return
	}
	th := &c.theme
	g.Fill(0, 0, width, g.H, ' ', th.StatusDim)
	titleStyle := th.Status
	if c.project.focused {
		titleStyle = th.ModeNormal
	}
	g.Fill(0, 0, width, 1, ' ', titleStyle)
	g.Text(0, 0, width, " Project ", titleStyle)
	for y := 1; y < g.H-2; y++ {
		index := c.project.top + y - 1
		if index >= len(c.project.entries) {
			break
		}
		entry := &c.project.entries[index]
		st := th.Text
		if index == c.project.selected {
			st = th.Selection
			if c.project.focused {
				st.Attr |= ui.Reverse
			}
		}
		g.Fill(0, y, width, 1, ' ', st)
		x := 1
		for range entry.depth {
			x = g.Text(x, y, width, "  ", st)
		}
		if entry.dir {
			marker := "▸ "
			if entry.expanded {
				marker = "▾ "
			}
			x = g.Text(x, y, width, marker, st)
		} else {
			x = g.Text(x, y, width, "  ", st)
		}
		g.Text(x, y, width, entry.name, st)
	}
	g.Text(0, g.H-2, width, " Space e: close ", th.StatusDim)
	for y := 0; y < g.H; y++ {
		g.Set(width, y, '│', th.StatusDim)
	}
}

func (c *Core) projectMouse(m Mouse) bool {
	width := c.projectWidth()
	if width == 0 || m.X < 0 || m.X >= width {
		return false
	}
	c.project.focused = true
	switch m.Action {
	case WheelUp:
		c.project.top = max(c.project.top-wheelStep, 0)
	case WheelDown:
		c.project.top = min(c.project.top+wheelStep, max(len(c.project.entries)-1, 0))
	case Press:
		index := c.project.top + m.Y - 1
		if m.Y > 0 && index >= 0 && index < len(c.project.entries) {
			c.project.selected = index
			c.projectActivate()
		}
	}
	return true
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
	case "?", "/":
		c.openQuickHelp()
	default:
		c.fail("unknown leader key " + key)
	}
}
