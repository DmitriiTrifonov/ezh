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

- Done: `internal/core/tile_slots.go` implements the slots (1 project, 3 problems, 4 git, 5 commit, 6 debug, 7 tests, 8 db, 9 chat; slot 2 reserved for Structure and says so). Digits are intercepted in the Space-leader path (`leaderKey` default branch) and via `componentLeaderKey` while a component tile is focused, reusing `toggleProject`/`toggleDebugPanel`/`toggleDock` so behavior matches `Ctrl-q a` and tool-strip clicks. Tiles that use Space as input (chat, commit, debug, db query editing) keep their in-tile meaning. Shortcuts added to the `F1` quick reference, `:help`, Find Action entries and the leader hint; docs updated (`docs/ARCHITECTURE.md`, `docs/ide.md`); tests in `internal/core/tile_slots_test.go`.
