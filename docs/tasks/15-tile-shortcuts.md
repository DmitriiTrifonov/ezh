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

- Implemented `Space 1..9` tool window shortcuts (task 15).
  - Slot map: 1 project · 2 structure (not implemented yet, points at `Space o`) ·
    3 problems · 4 git · 5 commit · 6 debug · 7 tests · 8 database · 9 chat (falls back
    to cycling visible panels like `Space i`).
  - `internal/core/tile_shortcuts.go`: `toolSlot`/`toggleToolTile` reuse the existing
    open/focus/hide helpers (`showPanel`, `FocusTerminal`, `collapseTerminal`,
    `reopenCollapsed`): hidden opens and focuses, visible-but-unfocused focuses,
    focused collapses into the status bar, collapsed reopens.
  - `leaderKey` (`internal/core/project.go`) handles the digits from the editor; a
    focused tool window consumes keys via `componentKey`, so `Space` also arms the
    same digits inside tiles that do not use Space themselves (project, problems,
    tests, git without the branch form, database outside editing); commit, debug
    and chat keep their own Space semantics.
  - Shortcuts listed in the `F1` quick reference, the `:help` manual (new
    "Tool windows" section) and the `Find Action`/Search Everywhere entries
    (`internal/core/palette.go`).
  - Tests in `internal/core/tile_shortcuts_test.go` cover the hidden → focused →
    hidden cycle, reopen from the collapsed bar, focus-when-visible, the prefix
    guards per tile kind, the unimplemented slot and both keymaps.
  - Docs: `docs/ARCHITECTURE.md` (section 7 and 7.1) and `docs/ide.md` updated.
