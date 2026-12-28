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

- Implemented `Space 1..9` in `internal/core/tile_slots.go`: `toggleTileSlot` maps slot 1 project, 3 problems, 4 git, 5 commit, 6 debug, 7 tests, 8 database, 9 agent chat/terminal (slot 2 reserved for the future Structure tile and reports that gracefully); `toggleTilePanel` applies the IDEA hidden→open+focus / visible→focus / focused→hide cycle including collapsed-bar reopen; `toggleAgentTile` handles the chat, PTY and collapsed-agent cases with an `AgentRun` fallback.
- Digits work from the editor leader (`leaderKey`) and from a focused component tile that does not use Space for its own input; chat, commit, debug and the database tile while editing SQL keep Space (`componentUsesSpace`).
- Documented in the `F1` quick reference, a new `:help` “Tool windows” section and `Find Action` details; `docs/ARCHITECTURE.md` §7/§7.1 and `docs/ide.md` updated.
- Tests in `internal/core/tile_slots_test.go` cover hidden→focused→hidden for project (both keymaps), slots 3/6/7/8, git/commit, the agent slot and the slot-2 skip; `make check` and `gofmt -l .` pass.
