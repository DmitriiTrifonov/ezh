# 05 — Persistent Branching Undo Tree

- **Status:** todo
- **Priority:** medium
- **Area:** Editor / Buffer
- **Related:** [06 — Vim Editing Features](06-vim-editing-features.md)

## Goal

Implement the real undo tree and on-disk persistence in `internal/undo` (currently a stub `doc.go`), replacing linear-only undo history and protecting edits across restarts and agent modifications.

## Scope

- Tree-based undo model storing edit deltas or immutable buffer snapshots, parent/children pointers, timestamps, and edit author tags (human, disk reload, agent id).
- Standard vim-compatible navigation: `u` (undo), `Ctrl-r` (redo along last-visited branch), plus branch/time commands (`:earlier`, `:later`, `g-`/`g+`).
- Optional `:undo` / undo-tree visualization panel or scratch view showing branches, timestamps, and authors with live preview and jump-to-state.
- On-disk persistence under `Paths.State/undo/<hash>.json` (or compact binary format):
  - atomic write on save (or debounced background save);
  - configurable enable/max-size/max-age under `[editor] undo_persist`;
  - verify file hash/size on load so externally diverged files don't silently apply corrupt history.
- Integrate with `internal/edit` and preserve author labels for agent/disk edits.

## Architecture Notes

- All persistence I/O must run off the core goroutine (server worker reading immutable snapshots).
- Store undo files strictly inside `config.Paths.State` (`EZH_HOME`).
- Guard against unbounded memory/disk growth (configurable node/byte cap).
- Update `docs/ARCHITECTURE.md` (sections 2.2, 5, 11).

## Acceptance Criteria

- [ ] Editing after an undo creates a new branch instead of discarding redo history.
- [ ] `u`, `Ctrl-r`, `g-`/`g+`, and `:earlier`/`:later` navigate the tree accurately.
- [ ] Undo history survives editor/session restart when persistence is enabled.
- [ ] Mismatched on-disk file content safely invalidates/skips stale undo history.
- [ ] Author metadata (user vs disk vs agent) is preserved on nodes.
- [ ] Undo-tree view lets the user inspect and restore earlier states.
- [ ] Unit tests cover branching, serialization, corruption handling, and limits; `make check` and `gofmt -l .` pass.

## Progress Log

- _Not started._
