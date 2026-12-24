package core

import (
	"strings"
	"unicode/utf8"

	"github.com/DmitriiTrifonov/ezh/internal/ui"
)

var dbTabLabels = [4]string{" 1 Connections ", " 2 Schema ", " 3 Query ", " 4 History "}

func (c *Core) dbSetView(view dbView) {
	c.db.view = view
	if view == dbViewSchema && len(c.db.schemaRows) == 0 && c.db.active != "" {
		c.requestDBSchema()
	}
}

func (c *Core) dbCycleView() {
	c.dbSetView(dbView((int(c.db.view) + 1) % 4))
}

func (c *Core) dbTileWidthHeight() (int, int) {
	if idx := c.terminalIndex(dbPanelID); idx >= 0 {
		_, _, w, h := c.terminalRect(idx)
		return max(w, 1), max(h-2, 1)
	}
	return max(c.w-2, 1), 5
}

func (c *Core) dbQueryVisibleRows() int {
	w, body := c.dbTileWidthHeight()
	qH := c.dbQueryAreaRows(body, w)
	return max(body-qH-1, 0)
}

func (c *Core) dbQueryAreaRows(bodyRows, width int) int {
	if bodyRows < 1 {
		return 0
	}
	qH := min(max(dbQueryRows(c.db.query, width), 1), max(bodyRows/2, 1))
	if bodyRows >= 2 && qH >= bodyRows {
		qH = bodyRows - 1
	}
	return qH
}

// dbTileKey handles keys while the database tile is focused.
func (c *Core) dbTileKey(key string) {
	if c.db.editing {
		c.dbEditKey(key)
		return
	}
	switch key {
	case "<Esc>", "q", "Q", "й", "Й":
		c.collapseTerminal(dbPanelID)
	case "1":
		c.dbSetView(dbViewConnections)
	case "2":
		c.dbSetView(dbViewSchema)
	case "3":
		c.dbSetView(dbViewQuery)
	case "4":
		c.dbSetView(dbViewHistory)
	case "<Tab>":
		c.dbCycleView()
	case "e", "i", "a", "E", "I", "A":
		if c.db.active == "" {
			c.fail("no active database: configure [databases.<name>] and :db use <name>")
			return
		}
		c.db.editing = true
		if key == "a" || key == "A" {
			c.db.cursor = len(c.db.query)
		}
	case "<CR>":
		if c.db.view == dbViewQuery {
			c.dbRun()
		} else {
			c.dbActivate()
		}
	case "<C-s>":
		c.dbRun()
	case "?":
		c.openHelp("databases")
	case "r", "R":
		c.requestDBSchema()
		c.info("loading database schema")
	case "s":
		c.dbSetView(dbViewSchema)
	case "j", "<Down>":
		c.dbMove(1)
	case "k", "<Up>":
		c.dbMove(-1)
	case "<PgDn>", "<C-d>":
		c.dbMove(c.dbPage())
	case "<PgUp>", "<C-u>":
		c.dbMove(-c.dbPage())
	case "H", "<Left>":
		if c.db.resultLeft > 0 {
			c.db.resultLeft--
		}
	case "L", "<Right>":
		if c.db.resultLeft+1 < len(c.db.result.Columns) {
			c.db.resultLeft++
		}
	case "y", "Y":
		c.dbCopyRow()
	case "<C-c>":
		if c.db.busy {
			c.dbCancel()
		} else {
			c.dbCopyRow()
		}
	}
}

func (c *Core) dbEditKey(key string) {
	switch key {
	case "<Esc>":
		c.db.editing = false
	case "<C-s>":
		c.dbRun()
	case "<C-c>":
		c.dbCancel()
	case "<CR>":
		c.dbInsertText("\n")
	case "<BS>":
		c.dbDeleteBack()
	case "<Delete>":
		c.dbDeleteForward()
	case "<Left>":
		c.dbMoveCursor(-1)
	case "<Right>":
		c.dbMoveCursor(1)
	case "<Home>":
		c.dbMoveHome()
	case "<End>":
		c.dbMoveEnd()
	case "<Up>":
		c.dbMoveQueryLine(-1)
	case "<Down>":
		c.dbMoveQueryLine(1)
	case "<C-u>":
		c.db.query = ""
		c.db.cursor = 0
	case "<Tab>":
		c.dbInsertText("  ")
	default:
		if r := keyText(key); r != 0 && r != '\n' {
			c.dbInsertRune(r)
		}
	}
}

func (c *Core) dbMoveHome() {
	cursor := clampByte(c.db.query, c.db.cursor)
	start := strings.LastIndexByte(c.db.query[:cursor], '\n') + 1
	c.db.cursor = start
}

func (c *Core) dbMoveEnd() {
	cursor := clampByte(c.db.query, c.db.cursor)
	if i := strings.IndexByte(c.db.query[cursor:], '\n'); i >= 0 {
		c.db.cursor = cursor + i
	} else {
		c.db.cursor = len(c.db.query)
	}
}

func (c *Core) dbMoveQueryLine(delta int) {
	width := c.db.inputWidth
	if width < 1 {
		width = 40
	}
	row, col := dbQueryPos(c.db.query, c.db.cursor, width)
	row = max(row+delta, 0)
	c.db.cursor = dbQueryOffsetAt(c.db.query, width, row, col)
}

func (c *Core) dbPage() int {
	rows := c.dbQueryVisibleRows()
	if c.db.view != dbViewQuery {
		_, body := c.dbTileWidthHeight()
		rows = body
	}
	return max(rows, 1)
}

func (c *Core) dbMove(delta int) {
	switch c.db.view {
	case dbViewConnections:
		if len(c.db.infos) == 0 {
			return
		}
		c.db.selected = min(max(c.db.selected+delta, 0), len(c.db.infos)-1)
		c.rebuildDBConnLines()
	case dbViewSchema:
		if len(c.db.schemaRows) == 0 {
			return
		}
		c.db.schemaSel = min(max(c.db.schemaSel+delta, 0), len(c.db.schemaRows)-1)
		_, body := c.dbTileWidthHeight()
		if c.db.schemaSel < c.db.schemaTop {
			c.db.schemaTop = c.db.schemaSel
		}
		if c.db.schemaSel >= c.db.schemaTop+body {
			c.db.schemaTop = c.db.schemaSel - body + 1
		}
	case dbViewHistory:
		if len(c.db.history) == 0 {
			return
		}
		c.db.histSel = min(max(c.db.histSel+delta, 0), len(c.db.history)-1)
		_, body := c.dbTileWidthHeight()
		if c.db.histSel < c.db.histTop {
			c.db.histTop = c.db.histSel
		}
		if c.db.histSel >= c.db.histTop+body {
			c.db.histTop = c.db.histSel - body + 1
		}
	case dbViewQuery:
		if !c.db.haveResult || len(c.db.result.Rows) == 0 {
			return
		}
		delta = max(min(delta, len(c.db.result.Rows)-1), -(len(c.db.result.Rows) - 1))
		c.db.resultRow = min(max(c.db.resultRow+delta, 0), len(c.db.result.Rows)-1)
		visible := max(c.dbQueryVisibleRows(), 1)
		if c.db.resultRow < c.db.resultTop {
			c.db.resultTop = c.db.resultRow
		}
		if c.db.resultRow >= c.db.resultTop+visible {
			c.db.resultTop = c.db.resultRow - visible + 1
		}
	}
}

// dbActivate performs Enter in a list view: select a connection, or load a
// schema item/history entry into the query editor.
func (c *Core) dbActivate() {
	switch c.db.view {
	case dbViewConnections:
		if c.db.selected < 0 || c.db.selected >= len(c.db.infos) {
			return
		}
		name := c.db.infos[c.db.selected].Name
		c.dbSelectConn(name)
		c.db.view = dbViewQuery
		c.db.editing = true
	case dbViewSchema:
		if c.db.schemaSel < 0 || c.db.schemaSel >= len(c.db.schemaRows) {
			return
		}
		row := c.db.schemaRows[c.db.schemaSel]
		if row.table == "" {
			return
		}
		sql := "SELECT * FROM " + row.table + " LIMIT 100;"
		if row.column != "" {
			sql = "SELECT " + row.column + " FROM " + row.table + " LIMIT 100;"
		}
		c.db.query = sql
		c.db.cursor = len(sql)
		c.db.view = dbViewQuery
		c.db.editing = true
	case dbViewHistory:
		if c.db.histSel < 0 || c.db.histSel >= len(c.db.history) {
			return
		}
		c.db.query = c.db.history[c.db.histSel]
		c.db.cursor = len(c.db.query)
		c.db.view = dbViewQuery
		c.db.editing = true
	}
}

func (c *Core) dbCopyRow() {
	if !c.db.haveResult || len(c.db.result.Rows) == 0 {
		c.fail("no result row to copy")
		return
	}
	rowIdx := min(max(c.db.resultRow, 0), len(c.db.result.Rows)-1)
	row := c.db.result.Rows[rowIdx]
	var b strings.Builder
	for i, cell := range row {
		if i > 0 {
			b.WriteByte('\t')
		}
		if cell.Null {
			b.WriteString("NULL")
		} else {
			b.WriteString(cell.Text)
		}
	}
	c.copyToClipboard(b.String())
}

// dbTileMouse handles clicks and the wheel inside the database tile.
func (c *Core) dbTileMouse(panel *terminalState, x, y, w, h int, m Mouse) {
	if m.Action == Press || m.Action == Context {
		c.FocusTerminal(panel.id)
	}
	contentRows := max(h-1, 0)
	localX, localY := m.X-x, m.Y-y
	switch m.Action {
	case WheelUp:
		c.dbMove(-wheelStep)
	case WheelDown:
		c.dbMove(wheelStep)
	case Press:
		if localY == 0 {
			c.dbHeaderClick(localX)
			return
		}
		bodyY := localY - 1
		if bodyY < 0 || bodyY >= max(contentRows-1, 0) {
			return
		}
		switch c.db.view {
		case dbViewConnections:
			if bodyY < len(c.db.infos) {
				c.db.selected = bodyY
				c.dbActivate()
				c.rebuildDBConnLines()
			}
		case dbViewSchema:
			index := c.db.schemaTop + bodyY
			if index >= 0 && index < len(c.db.schemaRows) {
				c.db.schemaSel = index
				c.dbActivate()
			}
		case dbViewHistory:
			index := c.db.histTop + bodyY
			if index >= 0 && index < len(c.db.history) {
				c.db.histSel = index
				c.dbActivate()
			}
		case dbViewQuery:
			body := max(contentRows-1, 0)
			qH := c.dbQueryAreaRows(body, w)
			if bodyY < qH {
				c.db.editing = true
				c.db.cursor = dbQueryOffsetAt(c.db.query, max(w, 1), bodyY, localX)
				return
			}
			row := bodyY - qH - 1
			if row >= 0 {
				index := c.db.resultTop + row
				if index >= 0 && index < len(c.db.result.Rows) {
					c.db.resultRow = index
				}
			}
		}
	}
}

func (c *Core) dbHeaderClick(localX int) {
	x := 0
	for i, label := range dbTabLabels {
		w := textCells(label)
		if localX >= x && localX < x+w {
			c.dbSetView(dbView(i))
			return
		}
		x += w
	}
}

// renderDBTile draws the database view inside the tile content rect (the
// status bar is drawn by renderTerminalPanel). It runs on the render path and
// must not allocate in steady state.
func (c *Core) renderDBTile(g *ui.Grid, x, y, w, h int, focused bool) ui.Cursor {
	cur := ui.Cursor{Shape: ui.CursorHidden}
	th := &c.theme
	if w <= 0 || h <= 0 {
		return cur
	}
	// View header row with clickable tabs.
	g.Fill(x, y, w, 1, ' ', th.Status)
	accent := ui.Style{Fg: th.ModeNormal.Bg, Bg: th.Status.Bg, Attr: ui.Bold}
	cx := x
	for i, label := range dbTabLabels {
		st := th.Status
		if dbView(i) == c.db.view {
			st = accent
		}
		next := g.Text(cx, y, x+w, label, st)
		if next == cx {
			break
		}
		cx = next
	}
	bodyY, bodyH := y+1, h-1
	if bodyH <= 0 {
		return cur
	}
	switch c.db.view {
	case dbViewConnections:
		c.renderDBConnections(g, x, bodyY, w, bodyH, focused)
	case dbViewSchema:
		c.renderDBSchema(g, x, bodyY, w, bodyH, focused)
	case dbViewHistory:
		c.renderDBHistory(g, x, bodyY, w, bodyH, focused)
	case dbViewQuery:
		cur = c.renderDBQuery(g, x, bodyY, w, bodyH, focused)
	}
	return cur
}

func (c *Core) renderDBConnections(g *ui.Grid, x, y, w, h int, focused bool) {
	th := &c.theme
	if len(c.db.infos) == 0 {
		g.Text(x+1, y, x+w, "No databases configured", th.StatusDim)
		if h > 1 {
			g.Text(x+1, y+1, x+w, "Add [databases.<name>] to config.toml · :db help", th.StatusDim)
		}
		return
	}
	top := 0
	if c.db.selected >= h {
		top = c.db.selected - h + 1
	}
	for row := 0; row < h; row++ {
		index := top + row
		if index >= len(c.db.connLines) {
			break
		}
		st := th.Text
		if index == c.db.selected {
			st = th.Selection
			if focused {
				st.Attr |= ui.Reverse
			}
		}
		g.Fill(x, y+row, w, 1, ' ', st)
		g.Text(x, y+row, x+w, c.db.connLines[index], st)
	}
	if h > len(c.db.infos)+1 {
		g.Text(x+1, y+len(c.db.infos)+1, x+w, "Enter use · e edit · ? help · 2 schema · 3 query · 4 history", th.StatusDim)
	}
}

func (c *Core) renderDBSchema(g *ui.Grid, x, y, w, h int, focused bool) {
	th := &c.theme
	if len(c.db.schemaRows) == 0 {
		msg := "No schema loaded · r refresh"
		if c.db.active == "" {
			msg = "No active database"
		}
		g.Text(x+1, y, x+w, msg, th.StatusDim)
		return
	}
	for row := 0; row < h; row++ {
		index := c.db.schemaTop + row
		if index >= len(c.db.schemaRows) {
			break
		}
		item := &c.db.schemaRows[index]
		st := th.Text
		if index == c.db.schemaSel {
			st = th.Selection
			if focused {
				st.Attr |= ui.Reverse
			}
		}
		g.Fill(x, y+row, w, 1, ' ', st)
		g.Text(x, y+row, x+w, item.label, st)
	}
}

func (c *Core) renderDBHistory(g *ui.Grid, x, y, w, h int, focused bool) {
	th := &c.theme
	if len(c.db.history) == 0 {
		g.Text(x+1, y, x+w, "No query history", th.StatusDim)
		return
	}
	for row := 0; row < h; row++ {
		index := c.db.histTop + row
		if index >= len(c.db.history) {
			break
		}
		st := th.Text
		if index == c.db.histSel {
			st = th.Selection
			if focused {
				st.Attr |= ui.Reverse
			}
		}
		g.Fill(x, y+row, w, 1, ' ', st)
		g.Text(x+1, y+row, x+w, c.db.history[index], st)
	}
}

func (c *Core) renderDBQuery(g *ui.Grid, x, y, w, h int, focused bool) ui.Cursor {
	cur := ui.Cursor{Shape: ui.CursorHidden}
	th := &c.theme
	if h <= 0 {
		return cur
	}
	c.db.inputWidth = max(w, 1)
	qH := c.dbQueryAreaRows(h, max(w, 1))
	cur = c.renderDBQueryInput(g, x, y, w, qH, focused)
	resY := y + qH
	resH := h - qH
	if resH <= 0 {
		return cur
	}
	if c.db.err != "" {
		g.Text(x+1, resY, x+w, c.db.err, th.Error)
		return cur
	}
	if c.db.busy {
		g.Text(x+1, resY, x+w, "running…  Ctrl-c cancels", th.StatusDim)
		return cur
	}
	if !c.db.haveResult {
		hint := "Ctrl-s run · e edit · 1-4 views · r schema"
		if c.db.active == "" {
			hint = "No active database: :db use <name>"
		}
		g.Text(x+1, resY, x+w, hint, th.StatusDim)
		return cur
	}
	if len(c.db.result.Columns) == 0 {
		g.Text(x+1, resY, x+w, "OK", th.StatusDim)
		return cur
	}
	// Result grid: header row plus scrolled rows.
	g.Fill(x, resY, w, 1, ' ', th.Status)
	cx := x
	for col := c.db.resultLeft; col < len(c.db.result.Columns); col++ {
		colW := 3
		if col < len(c.db.colWidths) {
			colW = c.db.colWidths[col]
		}
		if cx >= x+w {
			break
		}
		limit := min(cx+colW, x+w)
		g.Fill(cx, resY, limit-cx, 1, ' ', th.Status)
		g.Text(cx, resY, limit, c.db.result.Columns[col], th.Status)
		cx = limit
		if cx < x+w {
			g.Set(cx, resY, '│', th.StatusDim)
			cx++
		}
	}
	visible := max(resH-1, 0)
	if c.db.resultRow < c.db.resultTop {
		c.db.resultTop = c.db.resultRow
	}
	if c.db.resultRow >= c.db.resultTop+max(visible, 1) {
		c.db.resultTop = c.db.resultRow - max(visible, 1) + 1
	}
	for row := 0; row < visible; row++ {
		index := c.db.resultTop + row
		if index >= len(c.db.result.Rows) {
			break
		}
		st := th.Text
		if index == c.db.resultRow {
			st = th.Selection
			if focused && !c.db.editing {
				st.Attr |= ui.Reverse
			}
		}
		g.Fill(x, resY+1+row, w, 1, ' ', st)
		cx := x
		data := c.db.result.Rows[index]
		for col := c.db.resultLeft; col < len(c.db.result.Columns); col++ {
			colW := 3
			if col < len(c.db.colWidths) {
				colW = c.db.colWidths[col]
			}
			if cx >= x+w {
				break
			}
			limit := min(cx+colW, x+w)
			if col < len(data) {
				cell := data[col]
				if cell.Null {
					g.Text(cx, resY+1+row, limit, "NULL", th.StatusDim)
				} else {
					g.Text(cx, resY+1+row, limit, cell.Text, st)
				}
			}
			cx = limit
			if cx < x+w {
				g.Set(cx, resY+1+row, '│', th.StatusDim)
				cx++
			}
		}
	}
	return cur
}

func (c *Core) renderDBQueryInput(g *ui.Grid, x, y, w, h int, focused bool) ui.Cursor {
	cur := ui.Cursor{Shape: ui.CursorHidden}
	th := &c.theme
	if h <= 0 || w <= 0 {
		return cur
	}
	width := max(w, 1)
	st := th.Text
	if c.db.editing && focused {
		st = th.ModeInsert
	}
	// Scroll vertically so the cursor row stays visible while editing.
	startRow := 0
	curRow, curCol := 0, 0
	if c.db.editing {
		curRow, curCol = dbQueryPos(c.db.query, c.db.cursor, width)
		if curRow >= h {
			startRow = curRow - h + 1
		}
	}
	g.Fill(x, y, w, h, ' ', th.Text)
	row, col := 0, 0
	for _, r := range c.db.query {
		if r == '\r' {
			continue
		}
		if r == '\n' {
			row++
			col = 0
			continue
		}
		rw := dbRuneWidth(r)
		if col > 0 && col+rw > width {
			row++
			col = 0
		}
		if row >= startRow && row < startRow+h {
			rr := y + row - startRow
			if r == '\t' {
				for k := 0; k < rw && col+k < w; k++ {
					g.Set(x+col+k, rr, ' ', st)
				}
			} else {
				g.SetRune(x+col, rr, x+w, r, st)
			}
		}
		col += rw
		if col > width {
			col = width
		}
	}
	if c.db.editing && focused {
		cr := curRow - startRow
		if cr >= 0 && cr < h {
			cur = ui.Cursor{X: x + min(curCol, w-1), Y: y + cr, Shape: ui.CursorBar}
		}
	}
	return cur
}

// dbQueryPos returns the wrapped visual row and column of a byte cursor.
func dbQueryPos(s string, cursor, width int) (row, col int) {
	if width < 1 {
		width = 1
	}
	cur := clampByte(s, cursor)
	row, col = 0, 0
	for i, r := range s {
		if i >= cur {
			break
		}
		if r == '\r' {
			continue
		}
		if r == '\n' {
			row++
			col = 0
			continue
		}
		rw := dbRuneWidth(r)
		if col > 0 && col+rw > width {
			row++
			col = 0
		}
		col += rw
		if col > width {
			col = width
		}
	}
	return row, col
}

// dbQueryRows returns how many wrapped rows the query occupies.
func dbQueryRows(s string, width int) int {
	if width < 1 {
		width = 1
	}
	row, col := 0, 0
	for _, r := range s {
		if r == '\r' {
			continue
		}
		if r == '\n' {
			row++
			col = 0
			continue
		}
		rw := dbRuneWidth(r)
		if col > 0 && col+rw > width {
			row++
			col = 0
		}
		col += rw
		if col > width {
			col = width
		}
	}
	return row + 1
}

// dbQueryOffsetAt maps a clicked or arrow-target wrapped row/column to a byte
// offset in the query.
func dbQueryOffsetAt(s string, width, targetRow, targetCol int) int {
	if width < 1 {
		width = 1
	}
	if targetRow < 0 {
		return 0
	}
	row, col := 0, 0
	for i, r := range s {
		if r == '\r' {
			continue
		}
		if r == '\n' {
			if row == targetRow {
				return i
			}
			row++
			col = 0
			if row > targetRow {
				return i + utf8.RuneLen(r)
			}
			continue
		}
		rw := dbRuneWidth(r)
		if col > 0 && col+rw > width {
			row++
			col = 0
			if row > targetRow {
				return i
			}
		}
		if row == targetRow && col >= targetCol {
			return i
		}
		col += rw
		if col > width {
			col = width
		}
	}
	return len(s)
}
