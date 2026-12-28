# 15 — Tool Window Quick Shortcuts (`Space 1..9`)

- **Status:** done
- **Priority:** low
- **Area:** UX / Layout
- **Related:** None

## Goal

Add IntelliJ-style `Space 1..9` keybindings to toggle and focus docked tool windows (mentioned in `docs/ARCHITECTURE.md` section 7).

## Scope

- Define sensible default slot mapping (e.g., `1` Project, `2` Structure, `3` Problems, `4` Git, `5` Commit, `6` Debug, `7` Tests, `8` Database, `9` Chat/Terminal — skipping unimplemented slots gracefully or making slots configurable in `[editor.tiles]`).
- Pressing `Space <n>` when the tile is hidden opens and focuses it; when visible but unfocused, focuses it; when already focused, hides/collapses it (just like IDEA).
- Display the assigned shortcut digit subtly in tool-strip tooltips/help (`F1` quick reference, `:help`).
- Update `Find Action` (`Space a`) entries with the same shortcuts.

## Architecture Notes

- Reuse existing tile open/focus/hide logic (`core.terminalState` / `panelState` helpers) so behavior matches `Ctrl-q a` and tool-strip clicks.
- Keep render path allocation-free.
- Update `docs/ARCHITECTURE.md` and `docs/ide.md`.

## Acceptance Criteria

- [x] `Space 1..9` toggles/focuses/hides the mapped tool windows reliably.
- [x] Works identically in both `vim` and `select` keymaps.
- [x] Shortcuts appear in `F1` quick reference and `:help`.
- [x] Tests cover hidden → focused → hidden transitions; `make check` and `gofmt -l .` pass.

## Progress Log

- Implemented fixed `Space 1..9` mapping (no Structure tile: 2=Problems) in `internal/core/tile_shortcuts.go`, leader dispatch, tool-strip digits, F1/:help and Find Action entries; tests in `tile_shortcuts_test.go` (vim+select).
