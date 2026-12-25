package core

import (
	"strings"
	"unicode/utf8"

	"github.com/DmitriiTrifonov/ezh/internal/db"
	"github.com/DmitriiTrifonov/ezh/internal/ui"
)

// dbPanelID is the tile id of the database tool window.
const dbPanelID = "db"

// DBRequestKind is one asynchronous operation executed by the database
// worker off the core goroutine.
type DBRequestKind uint8

const (
	DBQuery DBRequestKind = iota + 1
	DBCancel
	DBSchema
)

// DBRequest is one database operation for the session's db worker.
type DBRequest struct {
	Kind DBRequestKind
	Conn string
	SQL  string
	Seq  int
}

type dbView uint8

const (
	dbViewConnections dbView = iota
	dbViewSchema
	dbViewQuery
	dbViewHistory
)

type dbSchemaRow struct {
	label  string
	table  string
	column string
}

type dbState struct {
	infos       []db.Info
	connLines   []string
	selected    int
	active      string
	activeDrive string
	view        dbView

	query      string
	cursor     int
	editing    bool
	inputWidth int

	seq       int
	schemaSeq int
	lastSQL   string
	req       *DBRequest
	busy      bool
	err       string

	result     db.Result
	haveResult bool
	colWidths  []int
	resultRow  int
	resultTop  int
	resultLeft int

	schema     []db.Table
	schemaRows []dbSchemaRow
	schemaSel  int
	schemaTop  int

	history []string
	histSel int
	histTop int

	status string
}

// SetDatabases installs the configured connection list from the server. The
// core never reads config.toml itself, matching the git/lsp workers.
func (c *Core) SetDatabases(infos []db.Info) {
	c.db.infos = append(c.db.infos[:0], infos...)
	if c.db.active == "" && len(infos) > 0 {
		c.db.active = infos[0].Name
		c.db.activeDrive = infos[0].Driver
	}
	found := false
	for i, info := range infos {
		if info.Name == c.db.active {
			c.db.activeDrive = info.Driver
			c.db.selected = i
			found = true
			break
		}
	}
	if !found {
		c.db.active = ""
		c.db.activeDrive = ""
		c.db.selected = 0
	}
	c.rebuildDBConnLines()
	c.updateDBStatus()
}

// SetDBHistory replaces the query history shown in the history view.
func (c *Core) SetDBHistory(history []string) {
	c.db.history = append(c.db.history[:0], history...)
	if len(c.db.history) > maxDBHistory {
		c.db.history = c.db.history[len(c.db.history)-maxDBHistory:]
	}
	c.db.histSel = min(c.db.histSel, max(len(c.db.history)-1, 0))
	c.db.histTop = 0
}

const maxDBHistory = 200

// TakeDBRequest returns the pending database operation, if any.
func (c *Core) TakeDBRequest() (DBRequest, bool) {
	if c.db.req == nil {
		return DBRequest{}, false
	}
	req := *c.db.req
	c.db.req = nil
	return req, true
}

// dbOpen reports whether the database view is docked as a tile.
func (c *Core) dbOpen() bool { return c.terminalIndex(dbPanelID) >= 0 }

// dbFocused reports whether the database tile has keyboard focus.
func (c *Core) dbFocused() bool { return c.terminal.id == dbPanelID }

// dbStatusLine is the tile shell's status-bar title.
func (c *Core) dbStatusLine() string {
	if c.db.status != "" {
		return c.db.status
	}
	return " DB "
}

func (c *Core) updateDBStatus() {
	var b strings.Builder
	b.WriteString(" DB")
	if c.db.active != "" {
		b.WriteString(" · ")
		b.WriteString(c.db.active)
		if c.db.activeDrive != "" {
			b.WriteString(" · ")
			b.WriteString(c.db.activeDrive)
		}
	}
	if c.db.busy {
		b.WriteString(" · running…")
	}
	if c.db.err != "" {
		b.WriteString(" · error")
	}
	if c.db.haveResult && c.db.result.Truncated {
		b.WriteString(" · truncated")
	}
	b.WriteString(" ")
	c.db.status = b.String()
	if index := c.terminalIndex(dbPanelID); index >= 0 {
		c.terminals[index].status = c.db.status
		if c.terminal.id == dbPanelID {
			c.terminal.status = c.db.status
		}
	}
}

func (c *Core) rebuildDBConnLines() {
	c.db.connLines = c.db.connLines[:0]
	for i, info := range c.db.infos {
		marker := "  "
		if i == c.db.selected {
			marker = "▸ "
		}
		if info.Name == c.db.active {
			marker = "● "
		}
		c.db.connLines = append(c.db.connLines, marker+info.Name+" ("+info.Driver+")")
	}
}

func (c *Core) rebuildDBSchemaRows() {
	c.db.schemaRows = c.db.schemaRows[:0]
	for _, t := range c.db.schema {
		label := "▾ " + t.Name
		if t.Kind != "" && t.Kind != "table" {
			label += " (" + t.Kind + ")"
		}
		c.db.schemaRows = append(c.db.schemaRows, dbSchemaRow{label: label, table: t.Name})
		for _, col := range t.Columns {
			c.db.schemaRows = append(c.db.schemaRows, dbSchemaRow{label: "    " + col, table: t.Name, column: col})
		}
	}
	c.db.schemaSel = min(c.db.schemaSel, max(len(c.db.schemaRows)-1, 0))
	c.db.schemaTop = min(c.db.schemaTop, max(len(c.db.schemaRows)-1, 0))
}

// showDBPanel docks the database tile. It focuses the tile when focus is true.
func (c *Core) showDBPanel(focus bool) {
	c.updateDBStatus()
	c.showPanel(terminalState{id: dbPanelID, title: "Database", kind: panelDB, status: c.dbStatusLine()})
	if !focus {
		c.FocusEditor()
	}
}

// dbCommand handles :db — open/use the database tile, run SQL and inspect the
// schema or history.
func (c *Core) dbCommand(arg string) {
	f := strings.Fields(arg)
	if len(f) == 0 {
		c.dbOpenTile()
		return
	}
	switch f[0] {
	case "open":
		c.dbOpenTile()
	case "list", "ls":
		c.db.view = dbViewConnections
		c.showDBPanel(true)
	case "connect", "use":
		if len(f) != 2 {
			c.fail("usage: :db use <name>")
			return
		}
		if !c.dbSelectConn(f[1]) {
			c.fail("unknown database " + f[1])
			return
		}
		c.db.view = dbViewQuery
		c.showDBPanel(true)
	case "query", "sql", "q":
		sql := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(arg), f[0]))
		if sql == "" {
			c.fail("usage: :db query <sql>")
			return
		}
		if c.db.active == "" {
			c.fail("no active database: configure [databases.<name>] and :db use <name>")
			return
		}
		c.db.query = sql
		c.db.cursor = len(sql)
		c.db.view = dbViewQuery
		c.showDBPanel(true)
		c.dbRun()
	case "schema", "tables":
		c.db.view = dbViewSchema
		c.showDBPanel(true)
		c.requestDBSchema()
	case "history":
		c.db.view = dbViewHistory
		c.showDBPanel(true)
	case "cancel":
		c.dbCancel()
	case "close":
		c.collapseTerminal(dbPanelID)
	case "help", "?":
		c.openHelp("databases")
	default:
		c.fail("usage: :db [open|list|use <name>|query <sql>|schema|history|help|cancel|close]")
	}
}

func (c *Core) dbOpenTile() {
	if c.db.active == "" && len(c.db.infos) > 0 {
		c.db.active = c.db.infos[0].Name
		c.db.activeDrive = c.db.infos[0].Driver
		c.rebuildDBConnLines()
	}
	if c.db.view == dbViewConnections && c.db.active != "" && c.db.haveResult {
		c.db.view = dbViewQuery
	}
	if len(c.db.infos) == 0 {
		c.db.view = dbViewConnections
	}
	c.showDBPanel(true)
}

func (c *Core) dbSelectConn(name string) bool {
	for i, info := range c.db.infos {
		if info.Name == name {
			prev := c.db.active
			// Switching away from a connection with a running query must
			// cancel that query and invalidate its response: otherwise
			// SetDBResult drops it (wrong connection) and busy stays set
			// forever, blocking every query on the new connection.
			if c.db.busy && prev != "" && prev != name {
				c.db.req = &DBRequest{Kind: DBCancel, Conn: prev, Seq: c.db.seq}
				c.db.seq++
				c.db.busy = false
			}
			c.db.schemaSeq++
			c.db.active = info.Name
			c.db.activeDrive = info.Driver
			c.db.selected = i
			c.db.schema = nil
			c.db.schemaRows = c.db.schemaRows[:0]
			c.db.schemaSel, c.db.schemaTop = 0, 0
			c.db.haveResult = false
			c.db.result = db.Result{}
			c.db.err = ""
			c.rebuildDBConnLines()
			c.updateDBStatus()
			return true
		}
	}
	return false
}

func (c *Core) dbRun() {
	if c.db.active == "" {
		c.fail("no active database: configure [databases.<name>] and :db use <name>")
		return
	}
	if c.db.busy {
		c.fail("database query is still running; Ctrl-c cancels it")
		return
	}
	sql := strings.TrimSpace(c.db.query)
	if sql == "" {
		c.fail("empty SQL query")
		return
	}
	c.db.seq++
	c.db.lastSQL = sql
	c.db.busy = true
	c.db.err = ""
	c.db.haveResult = false
	c.db.result = db.Result{}
	c.db.resultRow, c.db.resultTop, c.db.resultLeft = 0, 0, 0
	c.db.editing = false
	c.db.req = &DBRequest{Kind: DBQuery, Conn: c.db.active, SQL: sql, Seq: c.db.seq}
	c.updateDBStatus()
}

func (c *Core) dbCancel() {
	if !c.db.busy {
		c.info("no database query is running")
		return
	}
	c.db.req = &DBRequest{Kind: DBCancel, Conn: c.db.active, Seq: c.db.seq}
	c.info("canceling database query")
}

func (c *Core) requestDBSchema() {
	if c.db.active == "" {
		c.fail("no active database: configure [databases.<name>] and :db use <name>")
		return
	}
	c.db.schemaSeq++
	c.db.req = &DBRequest{Kind: DBSchema, Conn: c.db.active, Seq: c.db.schemaSeq}
}

// SetDBResult applies the answer of a query request. Responses for an older
// request sequence are dropped so a slow query cannot overwrite a newer one.
func (c *Core) SetDBResult(seq int, conn string, res db.Result, err error) {
	if seq != c.db.seq || conn != c.db.active {
		return
	}
	c.db.busy = false
	if err != nil {
		c.db.err = err.Error()
		c.db.haveResult = false
		c.db.result = db.Result{}
	} else {
		c.db.err = ""
		c.db.result = res
		c.db.haveResult = true
		c.db.resultRow, c.db.resultTop, c.db.resultLeft = 0, 0, 0
		c.dbAppendHistory(c.db.lastSQL)
	}
	c.db.computeWidths()
	c.updateDBStatus()
}

// SetDBSchema applies the answer of a schema request.
func (c *Core) SetDBSchema(seq int, conn string, tables []db.Table, err error) {
	if seq != c.db.schemaSeq || conn != c.db.active {
		return
	}
	if err != nil {
		c.db.err = err.Error()
		c.updateDBStatus()
		return
	}
	c.db.err = ""
	c.db.schema = append(c.db.schema[:0], tables...)
	c.db.schemaSel, c.db.schemaTop = 0, 0
	c.rebuildDBSchemaRows()
	c.updateDBStatus()
}

func (c *Core) dbAppendHistory(sql string) {
	sql = strings.TrimSpace(sql)
	if sql == "" {
		return
	}
	if n := len(c.db.history); n > 0 && c.db.history[n-1] == sql {
		return
	}
	c.db.history = append(c.db.history, sql)
	if len(c.db.history) > maxDBHistory {
		c.db.history = c.db.history[len(c.db.history)-maxDBHistory:]
	}
	c.db.histSel = len(c.db.history) - 1
	c.db.histTop = 0
}

// computeWidths measures result columns once so rendering never allocates.
func (s *dbState) computeWidths() {
	s.colWidths = s.colWidths[:0]
	for i, col := range s.result.Columns {
		w := textCells(col)
		for _, row := range s.result.Rows {
			if i < len(row) {
				if cw := textCells(row[i].Text); cw > w {
					w = cw
				}
			}
		}
		if w < 3 {
			w = 3
		}
		if w > 40 {
			w = 40
		}
		s.colWidths = append(s.colWidths, w)
	}
}

func textCells(s string) int {
	n := 0
	for _, r := range s {
		n += dbRuneWidth(r)
	}
	return n
}

func dbRuneWidth(r rune) int {
	if r == '\t' {
		return 2
	}
	w := ui.RuneWidth(r)
	if w < 1 {
		return 1
	}
	return w
}

// dbInsertText inserts text into the query at the cursor.
func (c *Core) dbInsertText(text string) {
	if text == "" {
		return
	}
	cursor := clampByte(c.db.query, c.db.cursor)
	c.db.query = c.db.query[:cursor] + text + c.db.query[cursor:]
	c.db.cursor = cursor + len(text)
	c.db.editing = true
}

// dbInsertRune inserts one rune into the query at the cursor.
func (c *Core) dbInsertRune(r rune) {
	if r == 0 {
		return
	}
	c.dbInsertText(string(r))
}

func clampByte(s string, pos int) int {
	if pos < 0 {
		return 0
	}
	if pos >= len(s) {
		return len(s)
	}
	for pos > 0 && !utf8.RuneStart(s[pos]) {
		pos--
	}
	return pos
}

func (c *Core) dbDeleteBack() {
	cursor := clampByte(c.db.query, c.db.cursor)
	if cursor == 0 {
		return
	}
	_, size := utf8.DecodeLastRuneInString(c.db.query[:cursor])
	c.db.query = c.db.query[:cursor-size] + c.db.query[cursor:]
	c.db.cursor = cursor - size
	c.db.editing = true
}

func (c *Core) dbDeleteForward() {
	cursor := clampByte(c.db.query, c.db.cursor)
	if cursor >= len(c.db.query) {
		return
	}
	_, size := utf8.DecodeRuneInString(c.db.query[cursor:])
	c.db.query = c.db.query[:cursor] + c.db.query[cursor+size:]
	c.db.editing = true
}

func (c *Core) dbMoveCursor(delta int) {
	cursor := clampByte(c.db.query, c.db.cursor)
	if delta < 0 {
		if cursor > 0 {
			_, size := utf8.DecodeLastRuneInString(c.db.query[:cursor])
			c.db.cursor = cursor - size
		}
		return
	}
	if cursor < len(c.db.query) {
		_, size := utf8.DecodeRuneInString(c.db.query[cursor:])
		c.db.cursor = cursor + size
	}
}
