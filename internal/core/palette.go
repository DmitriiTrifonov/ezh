package core

import (
	"io/fs"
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
)

type paletteItem struct {
	label   string
	path    string
	command string
	detail  string
}

type scoredPaletteItem struct {
	item  paletteItem
	score int
}

type paletteState struct {
	kind     paletteKind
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
	{label: "Save File", command: "write", detail: "Ctrl-s"},
	{label: "Toggle Project", command: "project", detail: "Space e"},
	{label: "Split Editor Right", command: "vsplit", detail: ":vsplit [file]"},
	{label: "Next Tab", command: "tabnext", detail: ":tabnext"},
	{label: "Previous Tab", command: "tabprev", detail: ":tabprev"},
	{label: "Close Tab", command: "tabclose", detail: ":tabclose"},
	{label: "Close Other Editors", command: "only", detail: ":only"},
	{label: "List Buffers", command: "buffers", detail: ":buffers"},
	{label: "Settings: Line Numbers On", command: "set number", detail: "editor.line_numbers"},
	{label: "Settings: Line Numbers Off", command: "set nonumber", detail: "editor.line_numbers"},
	{label: "Settings: Use Vim Keys", command: "keys vim", detail: "editor.keys"},
	{label: "Settings: Use Select Keys", command: "keys select", detail: "editor.keys"},
	{label: "Run Agent", command: "agent run", detail: "agents.default"},
	{label: "List Agents", command: "agent list", detail: "Space i"},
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
	c.filterPalette()
}

func (c *Core) openActions() {
	c.palette = paletteState{kind: paletteActions, width: 64}
	c.palette.all = append(c.palette.all, editorActions...)
	c.filterPalette()
}

func (c *Core) openContext(x, y int) {
	c.palette = paletteState{kind: paletteContext, x: x, y: y, width: 30}
	commands := []string{"write", "vsplit", "tabclose", "search", "actions", "project"}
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
		if score, ok := fuzzyScore(query, item.label); ok {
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
		if r := keyText(key); r != 0 && r != '\n' && c.palette.kind != paletteContext {
			c.palette.query = append(c.palette.query, r)
			c.filterPalette()
		}
	}
}

func (c *Core) paletteMove(delta int) {
	if len(c.palette.items) == 0 {
		return
	}
	c.palette.selected = min(max(c.palette.selected+delta, 0), len(c.palette.items)-1)
	if c.palette.selected < c.palette.top {
		c.palette.top = c.palette.selected
	}
	if c.palette.selected >= c.palette.top+8 {
		c.palette.top = c.palette.selected - 7
	}
}

func (c *Core) paletteActivate() {
	if c.palette.selected < 0 || c.palette.selected >= len(c.palette.items) {
		return
	}
	item := c.palette.items[c.palette.selected]
	c.palette.kind = 0
	if item.path != "" {
		if err := c.Open(item.path); err != nil {
			c.fail(err.Error())
		}
		return
	}
	c.exec(item.command)
}

func (c *Core) paletteMouse(m Mouse) bool {
	if c.palette.kind == 0 {
		return false
	}
	x, y, width, height := c.paletteRect()
	if m.Action == Press && (m.X < x || m.X >= x+width || m.Y < y || m.Y >= y+height) {
		c.palette.kind = 0
		return true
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
	if c.palette.kind == paletteContext {
		height = min(len(c.palette.items)+2, c.h)
		x = min(c.palette.x, max(c.w-width, 0))
		y = min(c.palette.y, max(c.h-height, 0))
	}
	return x, y, width, height
}

func (c *Core) renderPalette(g *ui.Grid, cur ui.Cursor) ui.Cursor {
	x, y, width, height := c.paletteRect()
	th := &c.theme
	g.Fill(x, y, width, height, ' ', th.Status)
	title := " Search Everywhere "
	prompt := "> "
	if c.palette.kind == paletteActions {
		title = " Find Action "
	} else if c.palette.kind == paletteContext {
		title = " Actions "
		prompt = ""
	}
	g.Fill(x, y, width, 1, ' ', th.ModeNormal)
	g.Text(x, y, x+width, title, th.ModeNormal)
	qx := g.Text(x+1, y+1, x+width, prompt, th.Status)
	for _, r := range c.palette.query {
		qx = g.SetRune(qx, y+1, x+width, r, th.Text)
	}
	rows := height - 2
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
	if c.palette.kind == paletteContext {
		return ui.Cursor{Shape: ui.CursorHidden}
	}
	return ui.Cursor{X: min(qx, x+width-1), Y: y + 1, Shape: ui.CursorBar}
}
