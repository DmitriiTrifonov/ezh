package core

import (
	"fmt"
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

type projectGitStatus uint8

const (
	projectGitNone projectGitStatus = iota
	projectGitAdded
	projectGitModified
	projectGitDeleted
	projectGitIgnored
)

type projectInputKind uint8

const (
	projectInputNone projectInputKind = iota
	projectInputNewFile
	projectInputNewDirectory
	projectInputRename
)

type projectState struct {
	root     string
	name     string
	entries  []projectEntry
	expanded map[string]bool
	selected int
	top      int
	statuses map[string]projectGitStatus
	input    projectInputKind
	base     string
	target   string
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
	if c.project.name == "" {
		c.project.name = projectDisplayName(c.project.root)
	}
}

// SetProject configures the session workspace directory and optional display
// name (such as an explicit session name). When dir is non-empty and the
// project root was not anchored by an open file, the project root is updated
// from dir.
func (c *Core) SetProject(dir, name string) {
	if dir != "" {
		if c.doc == nil || c.doc.Path == "" {
			c.project.root = projectRoot(dir)
			c.project.expanded = nil
		} else if c.project.root == "" {
			c.project.root = projectRoot(dir)
		}
	}
	if name != "" {
		c.project.name = name
	} else {
		c.project.name = projectDisplayName(c.project.root)
	}
}

// projectName returns the cached display name of the active project.
// Called on the render path; must not allocate.
func (c *Core) projectName() string { return c.project.name }

func projectDisplayName(dir string) string {
	if dir == "" {
		return ""
	}
	base := filepath.Base(filepath.Clean(dir))
	if base == "" || base == "." || base == string(filepath.Separator) {
		return ""
	}
	return base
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

// revealInProject opens and focuses the project tile, expands ancestor
// directories of the current file, and selects it in the tree.
func (c *Core) revealInProject() {
	if c.doc == nil || c.doc.Path == "" {
		c.fail("project: buffer has no file")
		return
	}
	if c.project.root == "" {
		c.initProject()
	}
	target := filepath.Clean(c.doc.Path)
	if abs, err := filepath.Abs(target); err == nil {
		target = abs
	}
	if !c.projectLocalPath(target) {
		if resolvedRoot, err := filepath.EvalSymlinks(c.project.root); err == nil {
			if resolvedTarget, err := filepath.EvalSymlinks(target); err == nil {
				if rel, err := filepath.Rel(resolvedRoot, resolvedTarget); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
					target = filepath.Join(c.project.root, rel)
				}
			}
		}
	}
	if !c.projectLocalPath(target) || target == c.project.root {
		c.fail("project: file is outside the project")
		return
	}
	c.expandProjectAncestors(filepath.Dir(target))
	c.showProjectPanel()
	if !c.projectSelectPath(target) {
		c.fail("project: file not found in tree")
	}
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

func (c *Core) updateProjectGitStatus() {
	c.project.statuses = make(map[string]projectGitStatus, len(c.git.status))
	for _, file := range c.git.status {
		path := filepath.Join(c.project.root, filepath.FromSlash(file.Path))
		status := gitFileStatusKind(file)
		c.project.statuses[path] = status
		for dir := filepath.Dir(path); dir != c.project.root && dir != filepath.Dir(dir); dir = filepath.Dir(dir) {
			if current := c.project.statuses[dir]; current == projectGitNone || current == projectGitIgnored && status != projectGitIgnored {
				c.project.statuses[dir] = status
			}
		}
	}
}

func (c *Core) gitStatusStyle(status projectGitStatus) ui.Style {
	switch status {
	case projectGitAdded:
		return c.theme.GitAdded
	case projectGitModified:
		return c.theme.GitModified
	case projectGitDeleted:
		return c.theme.GitDeleted
	case projectGitIgnored:
		return c.theme.GitIgnored
	default:
		return c.theme.Text
	}
}

func (c *Core) projectEntryStyle(entry *projectEntry) ui.Style {
	status := c.project.statuses[entry.path]
	if status == projectGitNone {
		for dir := filepath.Dir(entry.path); dir != c.project.root && dir != filepath.Dir(dir); dir = filepath.Dir(dir) {
			if c.project.statuses[dir] == projectGitIgnored {
				status = projectGitIgnored
				break
			}
		}
	}
	return c.gitStatusStyle(status)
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

const (
	projectActionOpen = iota + 1
	projectActionNewFile
	projectActionNewDirectory
	projectActionRename
	projectActionDelete
	projectActionCopyRelPath
	projectActionConfirmDelete
	projectActionDiffHead
)

func (c *Core) cmdPrompt() string {
	if c.test.argPrompt.active {
		return c.test.argPrompt.prompt
	}
	switch c.project.input {
	case projectInputNewFile:
		return "New file: "
	case projectInputNewDirectory:
		return "New directory: "
	case projectInputRename:
		return "Rename: "
	}
	return ":"
}

func (c *Core) projectRelPath(path string) string {
	if c.project.root == "" || path == "" {
		return path
	}
	rel, err := filepath.Rel(c.project.root, path)
	if err != nil {
		return path
	}
	return filepath.ToSlash(rel)
}

func (c *Core) projectSelectPath(path string) bool {
	for i, entry := range c.project.entries {
		if entry.path == path {
			c.project.selected = i
			rows := c.projectRows()
			if c.project.selected < c.project.top || c.project.selected >= c.project.top+rows {
				c.project.top = min(max(c.project.selected-rows/2, 0), max(len(c.project.entries)-rows, 0))
			}
			return true
		}
	}
	return false
}

func (c *Core) expandProjectAncestors(dir string) {
	if c.project.expanded == nil {
		c.project.expanded = map[string]bool{}
	}
	for d := filepath.Clean(dir); c.projectLocalPath(d); d = filepath.Dir(d) {
		c.project.expanded[d] = true
		if d == c.project.root || d == filepath.Dir(d) {
			break
		}
	}
}

func (c *Core) openProjectContext(x, y int) {
	if c.project.selected < 0 || c.project.selected >= len(c.project.entries) {
		return
	}
	entry := c.project.entries[c.project.selected]
	title := " " + entry.name + " "
	rel := c.projectRelPath(entry.path)
	width := min(max(28, ui.TextWidth(title)+2, ui.TextWidth(rel)+2), 48)
	c.palette = paletteState{kind: paletteProject, title: title, detail: rel, x: x, y: y, width: width}
	if !entry.dir {
		c.palette.all = append(c.palette.all, paletteItem{label: "Open", path: entry.path, action: projectActionOpen})
		if c.git.root != "" {
			c.palette.all = append(c.palette.all, paletteItem{label: "Diff with HEAD", path: entry.path, action: projectActionDiffHead})
		}
	}
	c.palette.all = append(c.palette.all,
		paletteItem{label: "New File…", path: entry.path, action: projectActionNewFile},
		paletteItem{label: "New Directory…", path: entry.path, action: projectActionNewDirectory},
		paletteItem{label: "Rename…", path: entry.path, action: projectActionRename},
		paletteItem{label: "Delete…", path: entry.path, action: projectActionDelete},
		paletteItem{label: "Copy Relative Path", path: entry.path, action: projectActionCopyRelPath},
	)
	c.palette.items = append(c.palette.items, c.palette.all...)
}

func (c *Core) openProjectRootContext(x, y int) {
	if c.project.root == "" {
		return
	}
	title := " " + filepath.Base(c.project.root) + " "
	width := min(max(28, ui.TextWidth(title)+2), 48)
	c.palette = paletteState{kind: paletteProject, title: title, x: x, y: y, width: width}
	c.palette.all = append(c.palette.all,
		paletteItem{label: "New File…", path: c.project.root, action: projectActionNewFile},
		paletteItem{label: "New Directory…", path: c.project.root, action: projectActionNewDirectory},
	)
	c.palette.items = append(c.palette.items, c.palette.all...)
}

func (c *Core) projectContextAction(item paletteItem) {
	switch item.action {
	case projectActionOpen:
		if err := c.Open(item.path); err != nil {
			c.fail(err.Error())
			return
		}
		c.FocusEditor()
	case projectActionDiffHead:
		c.git.req = &GitRequest{Kind: GitDiffRefs, RefA: "HEAD", Path: item.path}
		c.info("diffing " + c.projectRelPath(item.path) + " against HEAD")
	case projectActionNewFile, projectActionNewDirectory:
		c.project.base = item.path
		c.project.target = ""
		if info, err := os.Stat(item.path); err != nil || !info.IsDir() {
			c.project.base = filepath.Dir(item.path)
		}
		if item.action == projectActionNewFile {
			c.project.input = projectInputNewFile
		} else {
			c.project.input = projectInputNewDirectory
		}
		c.inCmd, c.cmd = true, c.cmd[:0]
	case projectActionRename:
		c.project.base = filepath.Dir(item.path)
		c.project.target = item.path
		c.project.input = projectInputRename
		c.inCmd, c.cmd = true, append(c.cmd[:0], []rune(filepath.Base(item.path))...)
	case projectActionDelete:
		rel := c.projectRelPath(item.path)
		title := " Delete " + filepath.Base(item.path) + "? "
		width := min(max(30, ui.TextWidth(title)+2, ui.TextWidth(rel)+2), 48)
		c.palette = paletteState{kind: paletteProjectDelete, title: title, detail: rel, x: c.palette.x, y: c.palette.y, width: width}
		c.palette.all = append(c.palette.all,
			paletteItem{label: "Delete", path: item.path, action: projectActionConfirmDelete},
			paletteItem{label: "Cancel"},
		)
		c.palette.items = append(c.palette.items, c.palette.all...)
		c.palette.selected = 1
	case projectActionCopyRelPath:
		c.copyToClipboard(c.projectRelPath(item.path))
	case projectActionConfirmDelete:
		c.deleteProjectPath(item.path)
	}
}

func (c *Core) applyProjectInput(name string) {
	kind, base, source := c.project.input, c.project.base, c.project.target
	c.project.input = projectInputNone
	c.project.target = ""
	name = strings.TrimSpace(name)
	if name == "" {
		return
	}
	target := filepath.Join(base, name)
	if !c.projectLocalPath(target) || target == c.project.root && kind == projectInputRename {
		c.fail("project: the path must stay inside the project")
		return
	}
	switch kind {
	case projectInputNewFile:
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			c.fail("new file: " + err.Error())
			return
		}
		file, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
		if err != nil {
			c.fail("new file: " + err.Error())
			return
		}
		if err := file.Close(); err != nil {
			c.fail("new file: " + err.Error())
			return
		}
		c.expandProjectAncestors(filepath.Dir(target))
		c.refreshProject()
		c.projectSelectPath(target)
		c.RequestGitRefresh(target)
		if err := c.Open(target); err != nil {
			c.fail(err.Error())
			return
		}
		c.FocusEditor()
	case projectInputNewDirectory:
		if err := os.MkdirAll(target, 0o755); err != nil {
			c.fail("new directory: " + err.Error())
			return
		}
		c.expandProjectAncestors(filepath.Dir(target))
		c.refreshProject()
		c.projectSelectPath(target)
		c.info("created " + c.projectRelPath(target))
	case projectInputRename:
		c.renameProjectPath(source, target, name)
	}
}

func (c *Core) projectLocalPath(path string) bool {
	rel, err := filepath.Rel(c.project.root, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func (c *Core) renameProjectPath(source, target, name string) {
	if source == "" {
		if c.project.selected < 0 || c.project.selected >= len(c.project.entries) {
			return
		}
		source = c.project.entries[c.project.selected].path
	}
	if source == c.project.root {
		c.fail("project: cannot rename the project root")
		return
	}
	if target == source {
		return
	}
	if _, err := os.Lstat(target); err == nil {
		c.fail(fmt.Sprintf("rename: %s already exists", name))
		return
	}
	if err := os.Rename(source, target); err != nil {
		c.fail("rename: " + err.Error())
		return
	}
	if c.project.expanded != nil {
		prefix := source + string(filepath.Separator)
		moved := map[string]bool{}
		for p, open := range c.project.expanded {
			if p == source || strings.HasPrefix(p, prefix) {
				delete(c.project.expanded, p)
				if open {
					moved[target+strings.TrimPrefix(p, source)] = true
				}
			}
		}
		for p := range moved {
			c.project.expanded[p] = true
		}
	}
	for _, tab := range c.tabs {
		if tab.doc.Path == source || strings.HasPrefix(tab.doc.Path, source+string(filepath.Separator)) {
			tab.doc.setPath(target + strings.TrimPrefix(tab.doc.Path, source))
		}
	}
	c.refreshProject()
	c.projectSelectPath(target)
	c.RequestGitRefresh(target)
	c.info("renamed to " + c.projectRelPath(target))
}

func (c *Core) deleteProjectPath(path string) {
	if path == c.project.root || !c.projectLocalPath(path) {
		c.fail("project: cannot delete the project root")
		return
	}
	for _, tab := range c.tabs {
		if tab.doc.Path == path || strings.HasPrefix(tab.doc.Path, path+string(filepath.Separator)) {
			c.fail("close the open file before deleting it")
			return
		}
	}
	if err := os.RemoveAll(path); err != nil {
		c.fail("delete: " + err.Error())
		return
	}
	c.project.selected = max(c.project.selected-1, 0)
	c.refreshProject()
	c.RequestGitRefresh(path)
	c.info("deleted " + c.projectRelPath(path))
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
		st := c.projectEntryStyle(entry)
		if index == c.project.selected {
			st.Bg = th.Selection.Bg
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
		if c.inCmd {
			c.cancelCmd()
		}
	}
	switch m.Action {
	case WheelUp:
		c.project.top = max(c.project.top-wheelStep, 0)
	case WheelDown:
		c.project.top = min(c.project.top+wheelStep, max(len(c.project.entries)-1, 0))
	case Press, Context:
		row := m.Y - y
		index := c.project.top + row
		if row < 0 || row >= max(h-1, 0) {
			return
		}
		if index >= 0 && index < len(c.project.entries) {
			c.project.selected = index
			if m.Action == Context {
				c.openProjectContext(m.X, m.Y)
			} else {
				c.projectActivate()
			}
		} else if m.Action == Context {
			c.openProjectRootContext(m.X, m.Y)
		}
	}
}

func (c *Core) leaderKey(key string) {
	switch key {
	case "1", "2", "3", "4", "5", "6", "7", "8", "9":
		c.toggleTileShortcut(key)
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
	case "m", "M", "ь", "Ь":
		c.toggleMarkdownPreview()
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
