package core

import "github.com/DmitriiTrifonov/ezh/internal/ui"

// Render draws a frame and any active overlay into g.
func (c *Core) Render(g *ui.Grid) ui.Cursor {
	cur := c.renderBase(g)
	if c.lsp.completion.active {
		cur = c.renderCompletion(g)
	}
	if c.palette.kind != 0 {
		cur = c.renderPalette(g, cur)
	}
	if c.lsp.hover.active {
		cur = c.renderHover(g)
	}
	if c.git.commit.active {
		cur = c.renderCommit(g)
	}
	if c.git.view.kind != gitViewNone {
		cur = c.renderGitView(g)
	}
	if c.merge.active {
		cur = c.renderMerge(g)
	}
	if c.approval.active {
		cur = c.renderApprovals(g, cur)
	}
	if c.question.active {
		cur = c.renderQuestions(g, cur)
	}
	return cur
}

// renderBase draws the main layout. Subgrids are reused so steady-state
// frames do not allocate.
func (c *Core) renderBase(g *ui.Grid) ui.Cursor {
	g.Resize(c.w, c.h)
	g.Fill(0, 0, g.W, g.H, ' ', c.theme.Text)
	if c.chat.active {
		return c.renderChat(g)
	}
	if c.review.kind != reviewNone {
		return c.renderReview(g)
	}
	if index := c.fullTerminalIndex(); index >= 0 {
		return c.renderTerminalPanel(g, &c.terminals[index], 0, 0, c.w, c.h, true)
	}
	if len(c.terminals) == 0 {
		return c.renderWorkspace(g)
	}

	x, y, w, h := c.editorArea()
	c.workspaceGrid.Resize(w, h)
	cur := c.renderWorkspace(&c.workspaceGrid)
	g.Blit(&c.workspaceGrid, x, y)
	if _, focused := c.ActiveTerminal(); focused {
		cur = ui.Cursor{Shape: ui.CursorHidden}
	} else if cur.Shape != ui.CursorHidden {
		cur.X += x
		cur.Y += y
	}

	for i := range c.terminals {
		tx, ty, tw, th := c.terminalRect(i)
		focused := c.terminals[i].id == c.terminal.id
		terminalCur := c.renderTerminalPanel(g, &c.terminals[i], tx, ty, tw, th, focused)
		if focused {
			cur = terminalCur
		}
	}
	separatorStyle := c.theme.StatusDim
	switch c.terminalDirection {
	case "left", "right":
		sx := x - 1
		if c.terminalDirection == "right" {
			sx = x + w
		}
		for sy := 0; sy < c.h; sy++ {
			g.Set(sx, sy, '│', separatorStyle)
		}
	default:
		sy := y - 1
		if c.terminalDirection == "bottom" {
			sy = y + h
		}
		for sx := 0; sx < c.w; sx++ {
			g.Set(sx, sy, '─', separatorStyle)
		}
	}
	return cur
}

func (c *Core) renderWorkspace(g *ui.Grid) ui.Cursor {
	if c.debug.visible && c.debugWidth() > 0 {
		c.renderDebug(g)
	} else if c.project.visible && c.projectWidth() > 0 {
		c.renderProject(g)
	}
	if c.splitValid() {
		return c.renderSplit(g)
	}
	if c.sidebarWidth() == 0 {
		return c.renderEditor(g)
	}
	x := c.editorX()
	c.editorGrid.Resize(c.editorWidth(), g.H)
	cur := c.renderEditor(&c.editorGrid)
	g.Blit(&c.editorGrid, x, 0)
	if cur.Shape != ui.CursorHidden {
		cur.X += x
	}
	return cur
}
