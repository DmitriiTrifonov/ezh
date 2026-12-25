package core

import (
	"github.com/DmitriiTrifonov/ezh/internal/ui"
	"github.com/DmitriiTrifonov/ezh/internal/vim"
)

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
	if c.lsp.signature.active && !c.lsp.completion.active && c.km.Mode() == vim.Insert {
		cur = c.renderSignature(g)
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
	if c.wrapPrompt.active {
		cur = c.renderWrapPrompt(g, cur)
	}
	if c.scrollPrompt.active {
		cur = c.renderScrollPrompt(g, cur)
	}
	if c.closePrompt.active {
		cur = c.renderClosePrompt(g, cur)
	}
	return cur
}

// renderBase draws the main layout. Subgrids are reused so steady-state
// frames do not allocate.
func (c *Core) renderBase(g *ui.Grid) ui.Cursor {
	g.Resize(c.w, c.h)
	g.Fill(0, 0, g.W, g.H, ' ', c.theme.Text)
	c.collapsedHits = c.collapsedHits[:0]
	c.agentTabHits = c.agentTabHits[:0]
	c.panelHints = c.panelHints[:0]
	if index := c.fullTerminalIndex(); index >= 0 && c.review.kind == reviewNone {
		return c.renderTerminalPanel(g, &c.terminals[index], 0, 0, c.w, c.h, true)
	}
	geo := c.dockGeometry()
	if len(c.terminals) == 0 && geo.stripW == 0 {
		return c.renderWorkspace(g)
	}
	if geo.stripW > 0 {
		c.renderToolStrip(g)
	}

	x, y, w, h := geo.edX, geo.edY, geo.edW, geo.edH
	c.workspaceGrid.Resize(w, h)
	cur := c.renderWorkspace(&c.workspaceGrid)
	g.Blit(&c.workspaceGrid, x, y)
	if _, focused := c.ActiveTerminal(); focused && !c.inCmd {
		cur = ui.Cursor{Shape: ui.CursorHidden}
	} else if cur.Shape != ui.CursorHidden {
		cur.X += x
		cur.Y += y
	}

	for i := range c.terminals {
		if !c.panelVisible(i) {
			continue
		}
		tx, ty, tw, th := c.terminalRect(i)
		focused := c.terminals[i].id == c.terminal.id
		terminalCur := c.renderTerminalPanel(g, &c.terminals[i], tx, ty, tw, th, focused)
		if focused && !c.inCmd {
			cur = terminalCur
		}
	}
	separatorStyle := c.theme.StatusDim
	if geo.hasLeft {
		sx := geo.stripW + geo.leftW
		for sy := 0; sy < c.h; sy++ {
			g.Set(sx, sy, '│', separatorStyle)
		}
	}
	if geo.hasRight {
		sx := c.w - geo.rightW - 1
		for sy := 0; sy < c.h; sy++ {
			g.Set(sx, sy, '│', separatorStyle)
		}
	}
	if geo.hasTop {
		sy := geo.topH
		for sx := geo.midX; sx < geo.midX+geo.midW; sx++ {
			g.Set(sx, sy, '─', separatorStyle)
		}
	}
	if geo.hasBottom {
		sy := c.h - geo.bottomH - 1
		for sx := geo.midX; sx < geo.midX+geo.midW; sx++ {
			g.Set(sx, sy, '─', separatorStyle)
		}
	}
	return cur
}

func (c *Core) renderWorkspace(g *ui.Grid) ui.Cursor {
	if c.review.kind != reviewNone {
		return c.renderReview(g)
	}
	if c.splitValid() {
		return c.renderSplit(g)
	}
	return c.renderEditor(g)
}
