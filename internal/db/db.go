// Package db wraps the psql, mysql and sqlite3 CLIs and models query results
// and schema for the database tool window (docs/ARCHITECTURE.md, section 9.1).
//
// Like internal/git, it never runs commands on the core goroutine: the server
// owns a Manager and applies results back through async core requests.
package db

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Driver names one supported database CLI.
type Driver string

const (
	Postgres Driver = "postgres"
	MySQL    Driver = "mysql"
	SQLite   Driver = "sqlite"
)

// Conn is one configured database connection.
type Conn struct {
	Name     string
	Driver   Driver
	URL      string // postgres connection string or URI
	URLEnv   string // environment variable holding the connection string
	Host     string
	Port     int
	User     string
	Database string
	Path     string // sqlite database file, relative to Root unless absolute
	Root     string // project root for relative sqlite paths
	ReadOnly bool
	Timeout  time.Duration
	Command  []string // optional executable + prefix args override
}

// Info is the display-only connection description pushed to the core.
type Info struct {
	Name   string
	Driver string
}

// Cell is one result value. Text is empty for SQL NULL.
type Cell struct {
	Text string
	Null bool
}

// Result is the output of one SQL statement.
type Result struct {
	Columns   []string
	Rows      [][]Cell
	Affected  int64
	HasAffect bool
	Tag       string
	Truncated bool
}

// Table is one schema entry and its columns.
type Table struct {
	Name    string
	Kind    string // table or view
	Columns []string
}

type entry struct {
	conn Conn
	mu   sync.Mutex
}

// Manager owns configured connections and serializes work per connection.
type Manager struct {
	mu      sync.Mutex
	entries map[string]*entry
	order   []string
	cancels map[string]context.CancelFunc
}

// NewManager wraps the given connections. Later duplicates of a name replace
// the earlier entry while keeping its display order.
func NewManager(conns []Conn) *Manager {
	m := &Manager{
		entries: make(map[string]*entry, len(conns)),
		cancels: make(map[string]context.CancelFunc),
	}
	for _, conn := range conns {
		if conn.Name == "" {
			continue
		}
		if _, ok := m.entries[conn.Name]; !ok {
			m.order = append(m.order, conn.Name)
		}
		m.entries[conn.Name] = &entry{conn: normalize(conn)}
	}
	return m
}

func normalize(c Conn) Conn {
	if c.Driver == "" {
		c.Driver = Postgres
	}
	if c.Timeout <= 0 {
		c.Timeout = 30 * time.Second
	}
	if c.Driver == SQLite && c.Path != "" && !filepath.IsAbs(c.Path) && c.Root != "" {
		c.Path = filepath.Join(c.Root, c.Path)
	}
	return c
}

// Infos lists connections in configuration order.
func (m *Manager) Infos() []Info {
	out := make([]Info, 0, len(m.order))
	for _, name := range m.order {
		e := m.entries[name]
		out = append(out, Info{Name: e.conn.Name, Driver: string(e.conn.Driver)})
	}
	return out
}

// Conn returns a copy of the named connection.
func (m *Manager) Conn(name string) (Conn, bool) {
	e, ok := m.entries[name]
	if !ok {
		return Conn{}, false
	}
	return e.conn, true
}

// Cancel aborts the running query on the named connection, if any.
func (m *Manager) Cancel(name string) {
	m.mu.Lock()
	cancel := m.cancels[name]
	m.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// CancelAll aborts every running query.
func (m *Manager) CancelAll() {
	m.mu.Lock()
	all := make([]context.CancelFunc, 0, len(m.cancels))
	for _, cancel := range m.cancels {
		all = append(all, cancel)
	}
	m.cancels = make(map[string]context.CancelFunc)
	m.mu.Unlock()
	for _, cancel := range all {
		cancel()
	}
}

// Query executes sql on the named connection.
func (m *Manager) Query(ctx context.Context, name, sql string) (Result, error) {
	e, ok := m.entries[name]
	if !ok {
		return Result{}, fmt.Errorf("unknown database %q", name)
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, e.conn.Timeout)
	defer cancel()
	m.mu.Lock()
	m.cancels[name] = cancel
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		delete(m.cancels, name)
		m.mu.Unlock()
	}()
	conn := e.conn
	argv, env, stdin, err := buildCommand(conn, sql, false)
	if err != nil {
		return Result{}, err
	}
	stdout, stderr, err := runCLI(ctx, argv, env, stdin)
	if err != nil {
		return Result{}, commandError(ctx, conn.Name, err, stderr)
	}
	switch conn.Driver {
	case Postgres, SQLite:
		return parseCSV(stdout)
	case MySQL:
		return parseMySQL(stdout)
	default:
		return Result{}, fmt.Errorf("unsupported driver %q", conn.Driver)
	}
}

// Schema lists tables and views with their columns.
func (m *Manager) Schema(ctx context.Context, name string) ([]Table, error) {
	e, ok := m.entries[name]
	if !ok {
		return nil, fmt.Errorf("unknown database %q", name)
	}
	conn := e.conn
	switch conn.Driver {
	case Postgres:
		res, err := m.Query(ctx, name, `
SELECT CASE WHEN table_schema = 'public' THEN table_name
            ELSE table_schema || '.' || table_name END AS table_name,
       column_name
FROM information_schema.columns
WHERE table_schema NOT IN ('pg_catalog', 'information_schema')
ORDER BY table_schema, table_name, ordinal_position`)
		if err != nil {
			return nil, err
		}
		return tablesFromRows(res), nil
	case MySQL:
		res, err := m.Query(ctx, name, `
SELECT table_name, column_name
FROM information_schema.columns
WHERE table_schema = DATABASE()
ORDER BY table_name, ordinal_position`)
		if err != nil {
			return nil, err
		}
		return tablesFromRows(res), nil
	case SQLite:
		list, err := m.Query(ctx, name, `
SELECT name, type FROM sqlite_master
WHERE type IN ('table', 'view') AND name NOT LIKE 'sqlite_%'
ORDER BY name`)
		if err != nil {
			return nil, err
		}
		var tables []Table
		for _, row := range list.Rows {
			if len(row) == 0 {
				continue
			}
			t := Table{Name: row[0].Text, Kind: "table"}
			if len(row) > 1 && row[1].Text != "" {
				t.Kind = row[1].Text
			}
			cols, err := m.Query(ctx, name, `PRAGMA table_info("`+strings.ReplaceAll(t.Name, `"`, `""`)+`")`)
			if err != nil {
				return nil, err
			}
			idx := columnIndex(cols.Columns, "name")
			if idx < 0 {
				idx = 1
			}
			for _, r := range cols.Rows {
				if idx >= 0 && idx < len(r) && !r[idx].Null && r[idx].Text != "" {
					t.Columns = append(t.Columns, r[idx].Text)
				}
			}
			tables = append(tables, t)
		}
		return tables, nil
	default:
		return nil, fmt.Errorf("unsupported driver %q", conn.Driver)
	}
}

func tablesFromRows(res Result) []Table {
	ti := columnIndex(res.Columns, "table_name")
	ci := columnIndex(res.Columns, "column_name")
	if ti < 0 {
		ti = 0
	}
	if ci < 0 {
		ci = 1
	}
	var tables []Table
	index := make(map[string]int)
	for _, row := range res.Rows {
		if ti >= len(row) {
			continue
		}
		name := row[ti].Text
		if name == "" {
			continue
		}
		pos, ok := index[name]
		if !ok {
			pos = len(tables)
			index[name] = pos
			tables = append(tables, Table{Name: name, Kind: "table"})
		}
		if ci < len(row) && row[ci].Text != "" {
			tables[pos].Columns = append(tables[pos].Columns, row[ci].Text)
		}
	}
	return tables
}

func columnIndex(columns []string, want string) int {
	for i, c := range columns {
		if strings.EqualFold(c, want) {
			return i
		}
	}
	return -1
}

func commandError(ctx context.Context, name string, err error, stderr []byte) error {
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return fmt.Errorf("%s: query timed out", name)
	}
	if errors.Is(ctx.Err(), context.Canceled) {
		return fmt.Errorf("%s: query canceled", name)
	}
	msg := strings.TrimSpace(string(stderr))
	if msg == "" {
		msg = err.Error()
	}
	return errors.New(msg)
}

func runCLI(ctx context.Context, argv []string, env []string, stdin string) ([]byte, []byte, error) {
	if len(argv) == 0 {
		return nil, nil, errors.New("empty command")
	}
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.Env = append(os.Environ(), env...)
	cmd.Stdin = strings.NewReader(stdin)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	return stdout.Bytes(), stderr.Bytes(), err
}

func buildCommand(c Conn, sql string, schema bool) (argv, env []string, stdin string, err error) {
	prefix := c.Command
	if len(prefix) == 0 {
		switch c.Driver {
		case Postgres:
			prefix = []string{"psql"}
		case MySQL:
			prefix = []string{"mysql"}
		case SQLite:
			prefix = []string{"sqlite3"}
		default:
			return nil, nil, "", fmt.Errorf("unsupported driver %q", c.Driver)
		}
	}
	if len(prefix) == 0 || prefix[0] == "" {
		return nil, nil, "", errors.New("empty database command")
	}
	argv = append(argv, prefix...)
	stdin = sql
	switch c.Driver {
	case Postgres:
		url := c.URL
		if url == "" && c.URLEnv != "" {
			url = os.Getenv(c.URLEnv)
		}
		argv = append(argv, "-X", "-q", "--csv", "-v", "ON_ERROR_STOP=1", "-P", `null=\N`)
		if url != "" {
			argv = append(argv, "-d", url)
		} else {
			if c.Host != "" {
				env = append(env, "PGHOST="+c.Host)
			}
			if c.Port > 0 {
				env = append(env, fmt.Sprintf("PGPORT=%d", c.Port))
			}
			if c.User != "" {
				env = append(env, "PGUSER="+c.User)
			}
			if c.Database != "" {
				env = append(env, "PGDATABASE="+c.Database)
			}
		}
		argv = append(argv, "-f", "-")
		env = append(env, "LC_ALL=C")
		if c.ReadOnly {
			env = append(env, "PGOPTIONS=-c default_transaction_read_only=on")
		}
	case MySQL:
		argv = append(argv, "--batch", "--column-names")
		if c.Host != "" {
			argv = append(argv, "-h", c.Host)
		}
		if c.Port > 0 {
			argv = append(argv, "-P", fmt.Sprint(c.Port))
		}
		if c.User != "" {
			argv = append(argv, "-u", c.User)
		}
		if c.Database != "" {
			argv = append(argv, c.Database)
		}
		env = append(env, "LC_ALL=C")
		if c.ReadOnly && !schema {
			stdin = "SET SESSION TRANSACTION READ ONLY;\n" + sql
		}
	case SQLite:
		if c.Path == "" {
			return nil, nil, "", errors.New("sqlite database path is empty")
		}
		if _, statErr := os.Stat(c.Path); statErr != nil {
			return nil, nil, "", fmt.Errorf("sqlite database %s: %w", c.Path, statErr)
		}
		argv = append(argv, "-csv", "-header")
		if c.ReadOnly {
			argv = append(argv, "-readonly")
		}
		argv = append(argv, "-cmd", `.nullvalue \N`, c.Path)
	default:
		return nil, nil, "", fmt.Errorf("unsupported driver %q", c.Driver)
	}
	return argv, env, stdin, nil
}
