# 10 — Per-Client UI State (True Multi-Client)

- **Status:** todo
- **Priority:** low
- **Area:** Server / Client / Core
- **Related:** None

## Goal

Move from tmux-style shared view state (where all attached TUI clients mirror the same active tab, cursor, scroll, and layout) to per-client UI state, fulfilling the multi-client architecture described in `docs/ARCHITECTURE.md` section 3.

## Scope

- Split shared document/workspace state (`BufferStore`, LSP, git, tasks, agents, DB, debugger) from per-client `ViewState` (screen dimensions, active tab/split, cursor/selection, scroll offset, active palette/modal, focused tile).
- Route input and resize notifications with client ID; render each client's `ui.Grid` independently at its own dimensions.
- Keep buffer edits, diagnostics, git status, and agent/chat updates synchronized across all connected clients.
- Decide/handle single-owner interactive prompts (approvals, `Agent asks`, unsaved close prompt) cleanly so two clients don't race to answer the same item.
- Preserve backward-compatible single-client performance and optional tmux-like "follow client" mode if desired.

## Architecture Notes

- Maintain strict single-goroutine ownership inside `core` — no shared mutable state across client goroutines.
- Preserve frame coalescing/diff merging per client in `internal/server/client.go`.
- Ensure `TestRenderDoesNotAllocate` stays green per client frame.
- Avoid breaking remote SSH clients or `client.Run` in-process tests.
- Update `docs/ARCHITECTURE.md` (sections 3 and 13).

## Acceptance Criteria

- [ ] Two attached clients can have different terminal sizes without resizing/clipping each other.
- [ ] Clients can view different tabs/files and scroll independently while seeing live edits to shared buffers.
- [ ] Approvals/questions resolve cleanly when answered by either client (no double-reply race).
- [ ] Detaching one client leaves others unaffected.
- [ ] Race tests (`go test -race`) pass with multiple concurrent clients; `make check` and `gofmt -l .` pass.

## Progress Log

- _Not started._
