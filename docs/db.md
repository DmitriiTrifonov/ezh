# Databases

The Database tile (`:tile db`, the `⌸` icon in the tool strip) runs SQL
against Postgres, MySQL and SQLite without leaving the editor. ezh wraps the
`psql`, `mysql` and `sqlite3` CLIs — there are no database drivers in the
binary — and every command runs off the editor's core goroutine, so a slow
query never blocks editing. SQL always goes over the CLI's stdin, never
through a shell.

## Configuring connections

Connections live in `config.toml` under `[databases.<name>]`. Passwords are
never stored there: use `url_env`, environment variables or the CLI's own
credential files. Unknown keys are an error, so a typo cannot pass silently.

Any number of connections may share a driver — each `[databases.<name>]`
section is independent, so you can have several Postgres, MySQL or SQLite
connections at once. Switch between them with `:db use <name>` or Enter in
the Connections tab; switching cancels a query still running on the
previous connection.

Postgres runs through `psql`; connect with a URL or libpq settings:

```toml
[databases.dev]
driver = "postgres"
url_env = "DEV_DATABASE_URL"   # postgres://user:pass@host:5432/mydb

[databases.prod]
driver = "postgres"            # a second postgres, by libpq settings
# host / port / user / database map to the PG* environment variables
# (PGHOST, PGPORT, PGUSER, PGDATABASE)
host = "prod.example.com"
port = 5432
user = "prod"
database = "prod"
read_only = true
```

MySQL runs through `mysql`; the password comes from `~/.my.cnf` or
`MYSQL_PWD`, never from the config:

```toml
[databases.app]
driver = "mysql"
host = "localhost"
port = 3306
user = "app"
database = "app"
```

SQLite runs through `sqlite3`; the path is relative to the project root and
the file must exist:

```toml
[databases.local]
driver = "sqlite"
path = "app.db"
```

Every connection accepts these keys:

| key                              | meaning                                                        |
| -------------------------------- | -------------------------------------------------------------- |
| `driver`                         | `postgres`, `mysql` or `sqlite`                                 |
| `url` / `url_env`                | connection URL, or the name of the env var holding it           |
| `host`, `port`, `user`, `database` | libpq/MySQL-style settings                                    |
| `path`                           | sqlite file, relative to the project root                       |
| `read_only`                      | `true` opens the connection read-only                           |
| `timeout`                        | query timeout, e.g. `"30s"` (default `30s`)                     |
| `command`                        | override the CLI binary and its arguments (used by tests)       |

`read_only` is enforced per driver: Postgres gets
`PGOPTIONS=-c default_transaction_read_only=on`, MySQL prefixes
`SET SESSION TRANSACTION READ ONLY;`, and sqlite opens with `-readonly`.

## Commands

```text
:db                 open the database tile
:db list            list configured connections
:db use <name>      connect to a configured database
:db query <sql>     run a query
:db schema          list tables and columns (r refreshes)
:db history         query history from this session
:db cancel          kill a running query (Ctrl-c in the tile)
:db help            the help section (? in the tile works too)
```

`:tile db` opens the tile on any side; `[editor.tiles] db` in `config.toml`
picks the default dock side (`bottom`).

## The Database tile

The tile has four clickable tabs (`Tab` cycles): `1 Connections`,
`2 Schema`, `3 Query`, `4 History`.

In the Query view:

- `e`/`i`/`a` edit the SQL — a multi-line input with a cursor; `Ctrl-s` or
  `Enter` runs it, `Esc` leaves the input.
- `j`/`k`, `Ctrl-d`/`Ctrl-u`, `PgUp`/`PgDn` scroll the result; `H`/`L` or the
  arrow keys move across columns.
- `y` or `Ctrl-c` copies the selected row as TSV to the system clipboard;
  `Ctrl-c` without a result cancels the running query.
- `r` refreshes the schema, `s` jumps to it, `?` opens help, `Esc`/`q` close
  the tile.

In the Schema view `Enter` inserts `SELECT * FROM <table> LIMIT 100;` (or a
single column when the cursor is on one); in History `Enter` re-runs the
selected statement. The query history (up to 200 entries) is appended to
`state/databases/history.jsonl`.

## Limits

- Results are capped at 1000 rows × 200 columns and marked `truncated`.
- Queries are killed on timeout (default 30s) and can be cancelled at any
  time with `Ctrl-c` or `:db cancel`.
- Responses with a stale sequence number are dropped, so a cancelled or
  superseded query can never paint over a newer one.

Core API/MCP tools for databases are not implemented yet.

## Implementation notes

`internal/db` wraps the `psql`, `mysql` and `sqlite3` CLIs. The core only records `core.DBRequest` (`DBQuery`/`DBCancel`/`DBSchema`) and renders the `panelDB` tile; `internal/server/db.go` runs the CLI off the core goroutine with a per-connection manager, cancels via `Manager.Cancel`, drops stale responses by sequence number and appends SQL to `Paths.State/databases/history.jsonl`. Result rows are capped (1000×200) and rendered allocation-free. Tests use fake CLI scripts; `EZH_DB_REAL=1 go test ./internal/db -run TestRealSQLite` checks a real `sqlite3`.
