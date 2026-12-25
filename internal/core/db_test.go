package core

import (
	"strings"
	"testing"

	"github.com/DmitriiTrifonov/ezh/internal/config"
	"github.com/DmitriiTrifonov/ezh/internal/db"
	"github.com/DmitriiTrifonov/ezh/internal/edit"
	"github.com/DmitriiTrifonov/ezh/internal/ui"
)

func newDBCore(t *testing.T) *Core {
	t.Helper()
	c, _ := newCore(t, "one\n")
	c.cfg.ToolStrip = true
	c.Resize(90, 24)
	c.SetDatabases([]db.Info{
		{Name: "dev", Driver: "postgres"},
		{Name: "local", Driver: "sqlite"},
	})
	return c
}

func TestDBToolStripIconOpensTile(t *testing.T) {
	c := newDBCore(t)
	var g ui.Grid
	c.Render(&g)

	index := -1
	for i, item := range toolStripItems {
		if item.name == "db" {
			index = i
		}
	}
	if index < 0 {
		t.Fatal("db icon missing from the tool strip")
	}
	y := c.toolStripY[index]
	if y < 0 {
		t.Fatal("db icon row was not rendered")
	}
	if cell := g.At(toolStripIconX, y).Ch; cell != '⌸' {
		t.Fatalf("db tool strip icon = %q, want ⌸", cell)
	}
	c.Mouse(Mouse{X: 1, Y: y, Action: Press})
	if !c.dbOpen() || !c.dbFocused() {
		t.Fatalf("clicking db icon did not open/focus the tile: open=%v focused=%v", c.dbOpen(), c.dbFocused())
	}
	if !strings.Contains(c.dbStatusLine(), "dev") {
		t.Fatalf("db status = %q", c.dbStatusLine())
	}
	// Clicking again collapses the tile.
	c.Mouse(Mouse{X: 1, Y: y, Action: Press})
	if c.dbOpen() {
		t.Fatal("second click on db icon did not collapse the tile")
	}
}

func TestDBQueryRunRenderAndCopy(t *testing.T) {
	c := newDBCore(t)
	keys(c, ":db query SELECT 1<CR>")
	req, ok := c.TakeDBRequest()
	if !ok || req.Kind != DBQuery || req.Conn != "dev" || req.SQL != "SELECT 1" {
		t.Fatalf("query request = %+v ok=%v", req, ok)
	}
	if !c.dbOpen() || !c.dbFocused() {
		t.Fatal(":db query did not open and focus the tile")
	}
	if !c.db.busy {
		t.Fatal("query not marked busy")
	}
	// A second query while busy is refused.
	keys(c, "<C-s>")
	if _, ok := c.TakeDBRequest(); ok {
		t.Fatal("busy query accepted a second request")
	}
	c.SetDBResult(req.Seq, "dev", db.Result{
		Columns: []string{"id", "name"},
		Rows: [][]db.Cell{
			{{Text: "1"}, {Text: "alice"}},
			{{Text: "2"}, {Null: true}},
		},
	}, nil)
	if c.db.busy || c.db.err != "" || !c.db.haveResult {
		t.Fatalf("state after result: busy=%v err=%q have=%v", c.db.busy, c.db.err, c.db.haveResult)
	}
	lines, _ := rows(c)
	joined := strings.Join(lines, "\n")
	if !strings.Contains(joined, "alice") || !strings.Contains(joined, "NULL") || !strings.Contains(joined, "id") {
		t.Fatalf("result not rendered:\n%s", joined)
	}
	// y copies the selected row as TSV.
	keys(c, "y")
	if clip, ok := c.TakeClipboard(); !ok || clip != "1\talice" {
		t.Fatalf("copied row = %q ok=%v", clip, ok)
	}
	keys(c, "j")
	keys(c, "<C-c>")
	if clip, ok := c.TakeClipboard(); !ok || clip != "2\tNULL" {
		t.Fatalf("copied second row = %q ok=%v", clip, ok)
	}

	// Typing in the editor area: e enters edit mode and Ctrl-s sends a new query.
	keys(c, "e<C-u>SELECT 2<C-s>")
	req, ok = c.TakeDBRequest()
	if !ok || req.Kind != DBQuery || req.SQL != "SELECT 2" || req.Seq <= 1 {
		t.Fatalf("edited query request = %+v ok=%v", req, ok)
	}
	// Stale result is ignored and the newer query stays busy.
	c.SetDBResult(1, "dev", db.Result{Columns: []string{"stale"}}, nil)
	if !c.db.busy || len(c.db.result.Columns) != 0 {
		t.Fatalf("stale result applied: busy=%v columns=%v", c.db.busy, c.db.result.Columns)
	}
	c.SetDBResult(req.Seq, "dev", db.Result{}, nil)
	if c.db.busy || c.db.err != "" {
		t.Fatalf("empty result state busy=%v err=%q", c.db.busy, c.db.err)
	}
}

func TestDBCancelAndError(t *testing.T) {
	c := newDBCore(t)
	keys(c, ":db query SELECT pg_sleep(5)<CR>")
	req, _ := c.TakeDBRequest()
	keys(c, "<C-c>")
	cancel, ok := c.TakeDBRequest()
	if !ok || cancel.Kind != DBCancel || cancel.Conn != "dev" {
		t.Fatalf("cancel request = %+v ok=%v", cancel, ok)
	}
	c.SetDBResult(req.Seq, "dev", db.Result{}, errString("query canceled"))
	if c.db.busy || !strings.Contains(c.db.err, "canceled") {
		t.Fatalf("cancel state busy=%v err=%q", c.db.busy, c.db.err)
	}
	lines, _ := rows(c)
	if !strings.Contains(strings.Join(lines, "\n"), "canceled") {
		t.Fatalf("error not rendered:\n%s", strings.Join(lines, "\n"))
	}
}

type errString string

func (e errString) Error() string { return string(e) }

func TestDBSchemaAndHistoryViews(t *testing.T) {
	c := newDBCore(t)
	c.SetDBSchema(1, "dev", []db.Table{
		{Name: "users", Kind: "table", Columns: []string{"id", "name"}},
		{Name: "active_users", Kind: "view", Columns: []string{"id"}},
	}, nil)
	keys(c, ":db schema<CR>")
	req, ok := c.TakeDBRequest()
	if !ok || req.Kind != DBSchema || req.Conn != "dev" {
		t.Fatalf("schema request = %+v ok=%v", req, ok)
	}
	c.SetDBSchema(req.Seq, "dev", []db.Table{
		{Name: "users", Kind: "table", Columns: []string{"id", "name"}},
	}, nil)
	lines, _ := rows(c)
	if !strings.Contains(strings.Join(lines, "\n"), "users") || !strings.Contains(strings.Join(lines, "\n"), "id") {
		t.Fatalf("schema not rendered:\n%s", strings.Join(lines, "\n"))
	}
	// Select the name column and press Enter to load a query.
	keys(c, "jj<CR>")
	if c.db.query != "SELECT name FROM users LIMIT 100;" || !c.db.editing {
		t.Fatalf("schema activation query = %q editing=%v", c.db.query, c.db.editing)
	}
	keys(c, "<Esc>")
	c.SetDBHistory([]string{"SELECT 1", "SELECT 2"})
	keys(c, "4j<CR>")
	if c.db.query != "SELECT 2" {
		t.Fatalf("history activation query = %q", c.db.query)
	}
	// Connections view switches active connection with Enter.
	keys(c, "<Esc>1j<CR>")
	if c.db.active != "local" {
		t.Fatalf("active connection = %q, want local", c.db.active)
	}
}

func TestDBMultiplePostgresConnections(t *testing.T) {
	c := newDBCore(t)
	c.SetDatabases([]db.Info{
		{Name: "dev", Driver: "postgres"},
		{Name: "prod", Driver: "postgres"},
		{Name: "local", Driver: "sqlite"},
	})
	// :db use switches between two connections of the same driver and
	// requests carry the chosen connection name.
	keys(c, ":db use prod<CR>")
	if c.db.active != "prod" || c.db.activeDrive != "postgres" {
		t.Fatalf("active = %q/%q, want prod/postgres", c.db.active, c.db.activeDrive)
	}
	c.FocusEditor()
	keys(c, ":db query SELECT 1<CR>")
	req, ok := c.TakeDBRequest()
	if !ok || req.Kind != DBQuery || req.Conn != "prod" || req.SQL != "SELECT 1" {
		t.Fatalf("prod query request = %+v ok=%v", req, ok)
	}
	c.SetDBResult(req.Seq, "prod", db.Result{Columns: []string{"n"}, Rows: [][]db.Cell{{{Text: "1"}}}}, nil)
	if c.db.busy || !c.db.haveResult {
		t.Fatalf("prod result state busy=%v have=%v", c.db.busy, c.db.haveResult)
	}
	// :db list shows every connection, several per driver included.
	c.FocusEditor()
	keys(c, ":db list<CR>")
	if c.db.view != dbViewConnections {
		t.Fatalf(":db list view = %v, want connections", c.db.view)
	}
	if len(c.db.connLines) != 3 {
		t.Fatalf("connection lines = %v", c.db.connLines)
	}
}

func TestDBSwitchWhileQueryRunning(t *testing.T) {
	c := newDBCore(t)
	c.SetDatabases([]db.Info{
		{Name: "dev", Driver: "postgres"},
		{Name: "prod", Driver: "postgres"},
	})
	keys(c, ":db query SELECT pg_sleep(5)<CR>")
	req, ok := c.TakeDBRequest()
	if !ok || !c.db.busy {
		t.Fatalf("query request = %+v ok=%v busy=%v", req, ok, c.db.busy)
	}
	// Switching to another postgres must cancel the old query instead of
	// leaving busy set forever when its (dropped) result arrives.
	c.FocusEditor()
	keys(c, ":db use prod<CR>")
	if c.db.busy {
		t.Fatal("busy still set after switching connections")
	}
	cancel, ok := c.TakeDBRequest()
	if !ok || cancel.Kind != DBCancel || cancel.Conn != "dev" {
		t.Fatalf("cancel request = %+v ok=%v, want DBCancel for dev", cancel, ok)
	}
	// The late result for the old connection is dropped by sequence.
	c.SetDBResult(req.Seq, "dev", db.Result{Columns: []string{"stale"}}, nil)
	if c.db.haveResult || c.db.busy {
		t.Fatalf("stale result applied: have=%v busy=%v", c.db.haveResult, c.db.busy)
	}
	// A query on the new connection is accepted immediately.
	c.FocusEditor()
	keys(c, ":db query SELECT 2<CR>")
	next, ok := c.TakeDBRequest()
	if !ok || next.Kind != DBQuery || next.Conn != "prod" || next.SQL != "SELECT 2" {
		t.Fatalf("prod query request = %+v ok=%v", next, ok)
	}
}

func TestDBHelpOpensDatabasesSection(t *testing.T) {
	c := newDBCore(t)
	keys(c, ":db help<CR>")
	if c.doc.Name != "[help]" {
		t.Fatalf(":db help opened tab %q, want [help]", c.doc.Name)
	}
	line := edit.LineOf(c.text(), head(c))
	found := false
	for l := max(line-1, 0); l <= min(line+1, edit.LastLine(c.text())); l++ {
		start, _ := c.text().LineStart(l)
		end, _ := c.text().LineEnd(l)
		if strings.Contains(string(c.text().Slice(start, end)), "Databases") {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf(":db help did not jump to the databases section (line %d)", line)
	}
	keys(c, ":q<CR>")
	// The ? key in the tile opens the same help.
	keys(c, ":db<CR>1?")
	if c.doc.Name != "[help]" {
		t.Fatalf("? in the tile opened tab %q, want [help]", c.doc.Name)
	}
}

func TestDBLayoutRoundTrip(t *testing.T) {
	c := newDBCore(t)
	keys(c, ":tile db<CR>")
	if !c.dbOpen() {
		t.Fatal(":tile db did not open the db tile")
	}
	c.FocusEditor()
	l := c.Layout()
	found := false
	for _, name := range l.Tiles {
		if name == "db" {
			found = true
		}
	}
	if !found {
		t.Fatalf("db tile not persisted: %#v", l.Tiles)
	}
	if l.Sides["db"] != "bottom" {
		t.Fatalf("db tile side = %q", l.Sides["db"])
	}
	c2, err := New(config.Default().Editor, c.doc.Path)
	if err != nil {
		t.Fatal(err)
	}
	c2.ApplyLayout(l)
	if !c2.dbOpen() {
		t.Fatal("db tile not restored by ApplyLayout")
	}
}

func TestDBRenderDoesNotAllocate(t *testing.T) {
	c := newDBCore(t)
	keys(c, ":db query SELECT 1<CR>")
	req, _ := c.TakeDBRequest()
	c.SetDBResult(req.Seq, "dev", db.Result{
		Columns: []string{"id", "name"},
		Rows: [][]db.Cell{
			{{Text: "1"}, {Text: "alice"}},
			{{Text: "2"}, {Null: true}},
		},
	}, nil)
	var g ui.Grid
	c.Render(&g)
	if n := testing.AllocsPerRun(50, func() { c.Render(&g) }); n != 0 {
		t.Fatalf("db tile Render allocated %.2f times per frame", n)
	}
	// Schema and history views also must stay allocation-free.
	c.SetDBSchema(1, "dev", []db.Table{{Name: "users", Columns: []string{"id", "name"}}}, nil)
	keys(c, "2")
	c.Render(&g)
	if n := testing.AllocsPerRun(50, func() { c.Render(&g) }); n != 0 {
		t.Fatalf("db schema Render allocated %.2f times per frame", n)
	}
	c.SetDBHistory([]string{"SELECT 1"})
	keys(c, "4")
	c.Render(&g)
	if n := testing.AllocsPerRun(50, func() { c.Render(&g) }); n != 0 {
		t.Fatalf("db history Render allocated %.2f times per frame", n)
	}
}

func TestDBQueryWrapEditing(t *testing.T) {
	c := newDBCore(t)
	keys(c, ":db query SELECT 1<CR>")
	req, _ := c.TakeDBRequest()
	c.SetDBResult(req.Seq, "dev", db.Result{}, nil)
	keys(c, "e<Home><Right><Right><BS>")
	if c.db.query != "SLECT 1" {
		// Home goes to line start, two right moves then backspace removes the second char.
		t.Fatalf("query after edit = %q", c.db.query)
	}
	keys(c, "<C-u>")
	if c.db.query != "" || c.db.cursor != 0 {
		t.Fatalf("C-u did not clear query: %q cursor=%d", c.db.query, c.db.cursor)
	}
	keys(c, "<CR>SELECT 3")
	if c.db.query != "\nSELECT 3" {
		t.Fatalf("newline insert = %q", c.db.query)
	}
	if rows := dbQueryRows("abc\ndef", 2); rows != 4 {
		t.Fatalf("dbQueryRows = %d, want 4", rows)
	}
	if off := dbQueryOffsetAt("abc\ndef", 2, 2, 0); off != 4 {
		t.Fatalf("dbQueryOffsetAt = %d, want 4", off)
	}
}
