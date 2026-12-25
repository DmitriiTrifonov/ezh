# 01 — Project-Wide Search & Replace

- **Status:** todo
- **Priority:** high
- **Area:** IDE / Search / Core API
- **Related:** [09 — Core API & MCP Parity](09-mcp-core-api-parity.md)

## Goal

Add fast project-wide text search (`live grep`) with preview, glob filtering, navigation to matches, and optional replace across results, while keeping the core loop non-blocking and the render path allocation-free.

## Scope

- Background project search worker (prefer `rg --json` when available, with a pure-Go fallback respecting `.gitignore` and skipping `.git`/binary/large files).
- Live-grep UI palette or bottom tool window:
  - regex/literal toggle, case-sensitivity toggle, and glob include/exclude filter;
  - match preview around the hit;
  - `Enter` jumps to file/line/col; `Tab` / action opens in split or replaces across matches.
- Safe replace-in-files flow:
  - preview affected files and hunks before applying;
  - apply open buffers through versioned edits (single undo group per buffer);
  - update closed files atomically via temp file + rename.
- Cancel stale in-flight searches when query or filters change.
- Keybinding / ex-command (e.g., `Space /`, `:grep <pattern>`).
- Expose `search.text` and `search.files` on the Core API (wired into MCP in task 09).

## Architecture Notes

- Follow the `core` request pattern (`core.SearchRequest` drained by a new `internal/server/search.go` worker) — never walk the filesystem or spawn `rg` on the core goroutine.
- Keep results bounded and pre-formatted so rendering stays zero-alloc.
- Drop stale responses via a monotonic request sequence number.
- No new external Go dependencies required; keep binary within the 15 MiB budget.
- Update `docs/ARCHITECTURE.md` and `docs/ide.md` when implemented.

## Acceptance Criteria

- [ ] Live search returns incremental/debounced results without blocking cursor or typing.
- [ ] Works both with `rg` installed and with the pure-Go fallback.
- [ ] Glob filtering, literal/regex toggle, and case sensitivity work.
- [ ] Jumping to a match opens the file at the exact line and column.
- [ ] Replace previews changes, respects open dirty buffers via versioned edits, and writes closed files atomically.
- [ ] Stale searches are cancelled and ignored by sequence number.
- [ ] Unit/integration tests cover worker, cancellation, fallback, and replace; `make check` and `gofmt -l .` pass.

## Progress Log

- _Not started._
