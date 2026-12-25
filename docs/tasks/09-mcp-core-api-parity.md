# 09 — Core API & MCP Parity

- **Status:** todo
- **Priority:** high
- **Area:** Agents / MCP / Core API
- **Related:** [01 — Project Search & Replace](01-project-search-replace.md)

## Goal

Close the gap between features already available in the editor UI and the tools exposed via Core API and `ezh mcp` (`internal/mcp/bridge.go`), so agents can use databases, search, git, and richer LSP queries directly.

## Scope

- **Databases** (explicitly noted as next step in `docs/ARCHITECTURE.md` section 9.1 and `AGENTS.md`):
  - `db.connections` / `db_connections`
  - `db.schema` / `db_schema`
  - `db.query` / `db_query` (respecting `read_only`, timeouts, row caps, and agent policy middleware)
- **Search & Syntax** (depends on task 01 for `search.text`):
  - `search.text` / `search_text`
  - `search.files` / `search_files`
  - `treesitter.query` / `treesitter_query`
- **Extended Git:**
  - `git.log` / `git_log`
  - `git.blame` / `git_blame`
  - `git.branches` / `git_branches`
  - `git.worktree.create` / `git_worktree_create`
- **Extended LSP:**
  - `lsp.symbols` / `lsp_symbols`
  - `lsp.workspaceSymbols` / `lsp_workspace_symbols`
  - `lsp.callHierarchy` / `lsp_call_hierarchy` (incoming/outgoing)
- Ensure every new Core API method flows through the per-connection `rpc.Middleware` policy engine (`allow`/`ask`/`deny`) and writes to the agent action journal (`state/agents/<id>.jsonl`).

## Architecture Notes

- Handlers must stay off the core goroutine when invoking external CLIs (`db`, `git`, `rg`), LSP, or tree-sitter.
- Respect `core` ownership via `Session.run` / `Session.call`.
- Keep MCP tool schemas concise and well-documented so agent context usage stays small.
- Update `docs/ARCHITECTURE.md`, `docs/agents.md`, and `docs/db.md`.

## Acceptance Criteria

- [ ] `db_connections`, `db_schema`, and `db_query` work via Core API and MCP with policy enforcement and `read_only` respected.
- [ ] `search_text`, `search_files`, and `treesitter_query` work via Core API and MCP.
- [ ] `git_log`, `git_blame`, `git_branches`, and `git_worktree_create` work via Core API and MCP.
- [ ] `lsp_symbols`, `lsp_workspace_symbols`, and `lsp_call_hierarchy` work via Core API and MCP.
- [ ] All new methods are covered by policy middleware and logged to the JSONL journal.
- [ ] Integration tests drive real Unix sockets with temp `EZH_HOME`; `make check` and `gofmt -l .` pass.

## Progress Log

- _Not started._
