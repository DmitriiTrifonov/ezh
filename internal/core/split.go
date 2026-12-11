package core

import (
	"fmt"

	"github.com/DmitriiTrifonov/ezh/internal/ui"
)

func (c *Core) splitValid() bool {
	return c.split && c.splitLeft >= 0 && c.splitRight >= 0 &&
		c.splitLeft < len(c.tabs) && c.splitRight < len(c.tabs) && c.splitLeft != c.splitRight
}

func (c *Core) openSplit(path string) error {
	c.syncTab()
	left := c.activeTab
	if path == "" {
		clone := &tabState{doc: c.doc, km: c.km}
		c.tabs = append(c.tabs, clone)
		c.loadTab(len(c.tabs) - 1)
	} else {
		if err := c.openTab(path); err != nil {
			return err
		}
	}
	if c.activeTab == left {
		return fmt.Errorf("choose another file for the split")
	}
	c.split = true
	c.splitLeft, c.splitRight = left, c.activeTab
	c.splitWidth = 0
	c.follow()
	return nil
}

func (c *Core) closeSplit() {
	if !c.splitValid() {
		return
	}
	c.split = false
	c.splitWidth = 0
	c.follow()
}

func (c *Core) splitOther(index int) int {
	if !c.splitValid() {
		return -1
	}
	if index == c.splitLeft {
		return c.splitRight
	}
	if index == c.splitRight {
		return c.splitLeft
	}
	return -1
}

func (c *Core) focusSplit(index int) {
	if !c.splitValid() || (index != c.splitLeft && index != c.splitRight) {
		return
	}
	c.switchTab(index)
}

func (c *Core) splitKey(key string) {
	switch key {
	case "h", "<Left>":
		c.focusSplit(c.splitLeft)
	case "l", "<Right>":
		c.focusSplit(c.splitRight)
	case "w", "<C-w>":
		c.focusSplit(c.splitOther(c.activeTab))
	case "c", "q":
		c.closeSplit()
	case "=":
		c.splitWidth = 0
	default:
		c.fail("unknown window command " + key)
	}
}

func (c *Core) splitRects() (leftX, leftW, rightX, rightW int, ok bool) {
	if !c.splitValid() {
		return 0, 0, 0, 0, false
	}
	_, _, workspaceWidth, _ := c.editorArea()
	total := max(workspaceWidth-1, 2)
	leftW = total / 2
	if c.splitWidth > 0 {
		leftW = min(max(c.splitWidth, 8), max(total-8, 8))
	}
	leftW = min(leftW, total-1)
	return 0, leftW, leftW + 1, total - leftW, true
}

func (c *Core) activeEditorRect() (int, int) {
	leftX, leftW, rightX, rightW, ok := c.splitRects()
	if !ok {
		return 0, 0
	}
	if c.activeTab == c.splitRight {
		return rightX, rightW
	}
	return leftX, leftW
}

func (c *Core) renderSplit(g *ui.Grid) ui.Cursor {
	leftX, leftW, rightX, rightW, _ := c.splitRects()
	active := c.activeTab
	inactive := c.splitOther(active)
	c.syncTab()
	c.renderSplitPane(g, inactive, leftX, leftW, rightX, rightW, &c.splitGrid)
	for y := 0; y < g.H; y++ {
		g.Set(rightX-1, y, '│', c.theme.StatusDim)
	}
	c.loadTab(active)
	x, w := c.activeEditorRect()
	c.editorGrid.Resize(w, g.H)
	cur := c.renderEditor(&c.editorGrid)
	g.Blit(&c.editorGrid, x, 0)
	if cur.Shape != ui.CursorHidden {
		cur.X += x
	}
	return cur
}

func (c *Core) renderSplitPane(g *ui.Grid, index, leftX, leftW, rightX, rightW int, grid *ui.Grid) {
	x, w := leftX, leftW
	if index == c.splitRight {
		x, w = rightX, rightW
	}
	c.loadTab(index)
	grid.Resize(w, g.H)
	c.renderEditor(grid)
	g.Blit(grid, x, 0)
}

func (c *Core) focusSplitAt(x int) {
	leftX, leftW, rightX, _, ok := c.splitRects()
	if !ok {
		return
	}
	if x >= leftX && x < leftX+leftW {
		c.focusSplit(c.splitLeft)
	} else if x >= rightX {
		c.focusSplit(c.splitRight)
	}
}

func (c *Core) splitMouse(m Mouse) bool {
	leftX, leftW, rightX, _, ok := c.splitRects()
	if !ok {
		return false
	}
	separator := rightX - 1
	if c.resizingSplit {
		if m.Action == Release {
			c.resizingSplit = false
			return true
		}
		if m.Action == Drag {
			c.splitWidth = m.X - leftX
			return true
		}
	}
	if m.Action == Press && m.X == separator {
		c.resizingSplit = true
		return true
	}
	if m.Action == Press {
		if m.X >= leftX && m.X < leftX+leftW {
			c.focusSplit(c.splitLeft)
		} else if m.X >= rightX {
			c.focusSplit(c.splitRight)
		}
	}
	return false
}
