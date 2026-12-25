package db

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func writeScript(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "fake-db")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestParseCSVNullsAndQuotes(t *testing.T) {
	res, err := parseCSV([]byte("id,name,note\n1,alice,\\N\n2,\"\",\"a,b\"\n3,bob,\"line1\nline2\"\n"))
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Columns) != 3 || res.Columns[0] != "id" || len(res.Rows) != 3 {
		t.Fatalf("parsed = %+v", res)
	}
	if !res.Rows[0][2].Null || res.Rows[0][1].Text != "alice" {
		t.Fatalf("null row = %+v", res.Rows[0])
	}
	if res.Rows[1][1].Null || res.Rows[1][1].Text != "" {
		t.Fatalf("empty string row = %+v", res.Rows[1])
	}
	if res.Rows[1][2].Text != "a,b" || res.Rows[2][2].Text != "line1\nline2" {
		t.Fatalf("quoted cells = %+v / %+v", res.Rows[1], res.Rows[2])
	}
}

func TestParseMySQL(t *testing.T) {
	res, err := parseMySQL([]byte("id\tname\tnote\n1\talice\t\\N\n2\tbob\ta\\tb\\\\c\n"))
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Columns) != 3 || len(res.Rows) != 2 {
		t.Fatalf("parsed = %+v", res)
	}
	if !res.Rows[0][2].Null {
		t.Fatalf("NULL not detected: %+v", res.Rows[0])
	}
	if res.Rows[1][2].Text != "a\tb\\c" {
		t.Fatalf("escapes = %q", res.Rows[1][2].Text)
	}
}

func TestParseTruncatesLargeResult(t *testing.T) {
	var b strings.Builder
	b.WriteString("id\n")
	for i := 0; i < maxResultRows+5; i++ {
		b.WriteString("1\n")
	}
	res, err := parseCSV([]byte(b.String()))
	if err != nil {
		t.Fatal(err)
	}
	if !res.Truncated || len(res.Rows) != maxResultRows {
		t.Fatalf("truncated=%v rows=%d", res.Truncated, len(res.Rows))
	}
}

func TestManagerQueryDrivers(t *testing.T) {
	dbFile := filepath.Join(t.TempDir(), "test.db")
	if err := os.WriteFile(dbFile, nil, 0o600); err != nil {
		t.Fatal(err)
	}

	argsFile := filepath.Join(t.TempDir(), "args")
	sqlFile := filepath.Join(t.TempDir(), "sql")
	t.Setenv("FAKE_ARGS", argsFile)
	t.Setenv("FAKE_SQL", sqlFile)

	script := writeScript(t, `
printf '%s\n' "$@" > "$FAKE_ARGS"
cat > "$FAKE_SQL"
printf 'id,name\n1,alice\n2,\\N\n'`)

	m := NewManager([]Conn{
		{Name: "pg", Driver: Postgres, URL: "postgres://u@h/db", Command: []string{script}, Timeout: time.Second},
		{Name: "my", Driver: MySQL, Host: "h", Port: 3307, User: "u", Database: "app", Command: []string{script}, Timeout: time.Second},
		{Name: "lite", Driver: SQLite, Path: dbFile, ReadOnly: true, Command: []string{script}, Timeout: time.Second},
	})
	if infos := m.Infos(); len(infos) != 3 || infos[0].Name != "pg" || infos[2].Driver != "sqlite" {
		t.Fatalf("infos = %+v", infos)
	}

	res, err := m.Query(context.Background(), "pg", "SELECT 1")
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Columns) != 2 || len(res.Rows) != 2 || !res.Rows[1][1].Null || res.Rows[0][1].Text != "alice" {
		t.Fatalf("pg result = %+v", res)
	}
	args, _ := os.ReadFile(argsFile)
	if !strings.Contains(string(args), "--csv") || !strings.Contains(string(args), "postgres://u@h/db") {
		t.Fatalf("pg args = %q", args)
	}
	sql, _ := os.ReadFile(sqlFile)
	if string(sql) != "SELECT 1" {
		t.Fatalf("pg stdin = %q", sql)
	}

	scriptMy := writeScript(t, `
printf '%s\n' "$@" > "$FAKE_ARGS"
cat > "$FAKE_SQL"
printf 'id\tname\n1\talice\n2\t\\N\n'`)
	m2 := NewManager([]Conn{{Name: "my", Driver: MySQL, Host: "h", Port: 3307, User: "u", Database: "app", ReadOnly: true, Command: []string{scriptMy}, Timeout: time.Second}})
	res, err = m2.Query(context.Background(), "my", "SELECT 1")
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Rows) != 2 || !res.Rows[1][1].Null {
		t.Fatalf("mysql result = %+v", res)
	}
	args, _ = os.ReadFile(argsFile)
	if !strings.Contains(string(args), "--batch") || !strings.Contains(string(args), "-P\n3307") {
		t.Fatalf("mysql args = %q", args)
	}
	sql, _ = os.ReadFile(sqlFile)
	if !strings.HasPrefix(string(sql), "SET SESSION TRANSACTION READ ONLY;") {
		t.Fatalf("mysql readonly stdin = %q", sql)
	}

	_, err = m.Query(context.Background(), "lite", "SELECT 1")
	if err != nil {
		t.Fatal(err)
	}
	args, _ = os.ReadFile(argsFile)
	if !strings.Contains(string(args), "-readonly") || !strings.Contains(string(args), dbFile) {
		t.Fatalf("sqlite args = %q", args)
	}
}

// TestManagerMultiplePostgres checks that several connections of the same
// driver are kept separate: a URL-based one and a host/port-based one each
// reach the CLI with their own settings.
func TestManagerMultiplePostgres(t *testing.T) {
	argsFile := filepath.Join(t.TempDir(), "args")
	t.Setenv("FAKE_ARGS", argsFile)
	script := writeScript(t, `
cat >/dev/null
printf '%s\n' "$@" > "$FAKE_ARGS"
# Echo the connection identity as the single result row: the -d URL when
# present, otherwise the libpq environment.
url=""; prev=""
for a in "$@"; do if [ "$prev" = "-d" ]; then url="$a"; fi; prev="$a"; done
if [ -n "$url" ]; then printf 'conn\n%s\n' "$url"; else printf 'conn\n%s@%s:%s/%s\n' "$PGUSER" "$PGHOST" "$PGPORT" "$PGDATABASE"; fi`)
	m := NewManager([]Conn{
		{Name: "dev", Driver: Postgres, URL: "postgres://dev@devhost:5432/devdb", Command: []string{script}, Timeout: time.Second},
		{Name: "prod", Driver: Postgres, Host: "prodhost", Port: 6432, User: "produser", Database: "proddb", Command: []string{script}, Timeout: time.Second},
		{Name: "analytics", Driver: Postgres, URL: "postgres://an@anhost:5432/anal", Command: []string{script}, Timeout: time.Second},
	})
	if infos := m.Infos(); len(infos) != 3 {
		t.Fatalf("infos = %+v", infos)
	}
	for name, want := range map[string]string{
		"dev":       "postgres://dev@devhost:5432/devdb",
		"prod":      "produser@prodhost:6432/proddb",
		"analytics": "postgres://an@anhost:5432/anal",
	} {
		res, err := m.Query(context.Background(), name, "SELECT 1")
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if len(res.Rows) != 1 || len(res.Rows[0]) != 1 || res.Rows[0][0].Text != want {
			t.Fatalf("%s routed to %+v, want %q", name, res.Rows, want)
		}
	}
	if _, err := m.Query(context.Background(), "staging", "SELECT 1"); err == nil {
		t.Fatal("query on unknown connection succeeded")
	}
}

func TestManagerURLEnv(t *testing.T) {
	argsFile := filepath.Join(t.TempDir(), "args")
	t.Setenv("FAKE_ARGS", argsFile)
	t.Setenv("MY_DB_URL", "postgres://env@host/db")
	script := writeScript(t, `
printf '%s\n' "$@" > "$FAKE_ARGS"
cat >/dev/null
printf 'ok\n1\n'`)
	m := NewManager([]Conn{{Name: "env", Driver: Postgres, URLEnv: "MY_DB_URL", Command: []string{script}}})
	if _, err := m.Query(context.Background(), "env", "SELECT 1"); err != nil {
		t.Fatal(err)
	}
	args, _ := os.ReadFile(argsFile)
	if !strings.Contains(string(args), "postgres://env@host/db") {
		t.Fatalf("url_env not passed: %q", args)
	}
}

func TestManagerSchema(t *testing.T) {
	script := writeScript(t, `
cat >/dev/null
printf 'table_name,column_name\nusers,id\nusers,name\norders,id\n'`)
	m := NewManager([]Conn{{Name: "pg", Driver: Postgres, Command: []string{script}}})
	tables, err := m.Schema(context.Background(), "pg")
	if err != nil {
		t.Fatal(err)
	}
	if len(tables) != 2 || tables[0].Name != "users" || len(tables[0].Columns) != 2 || tables[1].Columns[0] != "id" {
		t.Fatalf("tables = %+v", tables)
	}

	dbFile := filepath.Join(t.TempDir(), "schema.db")
	if err := os.WriteFile(dbFile, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	sqliteScript := writeScript(t, `
in=$(cat)
case "$in" in
  *sqlite_master*)
    printf 'name,type\nusers,table\nactive_users,view\n';;
  *active_users*)
    printf 'cid,name\n0,id\n';;
  *)
    printf 'cid,name\n0,id\n1,name\n';;
esac`)
	m = NewManager([]Conn{{Name: "lite", Driver: SQLite, Path: dbFile, Command: []string{sqliteScript}}})
	tables, err = m.Schema(context.Background(), "lite")
	if err != nil {
		t.Fatal(err)
	}
	if len(tables) != 2 || tables[0].Kind != "table" || tables[0].Columns[1] != "name" || tables[1].Kind != "view" || tables[1].Columns[0] != "id" {
		t.Fatalf("sqlite tables = %+v", tables)
	}
}

func TestRealSQLite(t *testing.T) {
	if os.Getenv("EZH_DB_REAL") == "" {
		t.Skip("set EZH_DB_REAL=1 to run against the real sqlite3 CLI")
	}
	bin, err := exec.LookPath("sqlite3")
	if err != nil {
		t.Skip("sqlite3 is not installed")
	}
	dbFile := filepath.Join(t.TempDir(), "real.db")
	setup := exec.Command(bin, dbFile, "CREATE TABLE users(id INTEGER, name TEXT); INSERT INTO users VALUES (1,'alice'),(2,NULL);")
	if out, err := setup.CombinedOutput(); err != nil {
		t.Fatalf("sqlite3 setup: %v\n%s", err, out)
	}
	m := NewManager([]Conn{{Name: "real", Driver: SQLite, Path: dbFile}})
	res, err := m.Query(context.Background(), "real", "SELECT id, name FROM users ORDER BY id")
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Columns) != 2 || len(res.Rows) != 2 || res.Rows[0][1].Text != "alice" || !res.Rows[1][1].Null {
		t.Fatalf("real sqlite result = %+v", res)
	}
	tables, err := m.Schema(context.Background(), "real")
	if err != nil {
		t.Fatal(err)
	}
	if len(tables) != 1 || tables[0].Name != "users" || len(tables[0].Columns) != 2 || tables[0].Columns[1] != "name" {
		t.Fatalf("real sqlite schema = %+v", tables)
	}
}

func TestManagerErrorsTimeoutCancel(t *testing.T) {
	errScript := writeScript(t, `cat >/dev/null; echo 'relation "x" does not exist' >&2; exit 1`)
	m := NewManager([]Conn{{Name: "err", Driver: Postgres, Command: []string{errScript}}})
	if _, err := m.Query(context.Background(), "err", "SELECT * FROM x"); err == nil || !strings.Contains(err.Error(), "relation") {
		t.Fatalf("error = %v", err)
	}
	if _, err := m.Query(context.Background(), "missing", "SELECT 1"); err == nil {
		t.Fatal("unknown connection did not fail")
	}

	slow := writeScript(t, `exec sleep 5`)
	m = NewManager([]Conn{{Name: "slow", Driver: Postgres, Command: []string{slow}, Timeout: 60 * time.Millisecond}})
	if _, err := m.Query(context.Background(), "slow", "SELECT 1"); err == nil || !strings.Contains(err.Error(), "timed out") {
		t.Fatalf("timeout error = %v", err)
	}

	slow2 := writeScript(t, `exec sleep 5`)
	m = NewManager([]Conn{{Name: "slow", Driver: Postgres, Command: []string{slow2}, Timeout: 5 * time.Second}})
	done := make(chan error, 1)
	go func() {
		_, err := m.Query(context.Background(), "slow", "SELECT 1")
		done <- err
	}()
	time.Sleep(80 * time.Millisecond)
	m.Cancel("slow")
	select {
	case err := <-done:
		if err == nil || !strings.Contains(err.Error(), "canceled") {
			t.Fatalf("cancel error = %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("query did not stop after Cancel")
	}
}
