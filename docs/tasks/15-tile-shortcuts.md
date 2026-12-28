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

- _Not started._

## Implementation

- `internal/core/tile_shortcuts.go`: fixed `Space 1..9` mapping (1 project, 2 Structure — unimplemented, reports that and opens nothing, 3 problems, 4 git, 5 commit, 6 debug, 7 tests, 8 database, 9 agent/chat). Hidden opens and focuses, visible unfocused focuses, focused collapses, via the existing show/collapse helpers. In focused project/problems/debug/test tiles `Space` + digit works too; git/commit/chat/db keep their own digit/input bindings and use the leader from the editor.
- Digits shown dimly next to tool-strip icons; listed in `F1`/`:help` and Find Action details.
- Tests: `internal/core/tile_shortcuts_test.go` covers hidden → focused → hidden for every slot, Structure no-op, agent without agent, both keymaps, help/Find Action entries.
