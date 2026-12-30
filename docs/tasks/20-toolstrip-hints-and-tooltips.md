# 20 — Tool-Strip Clean Icons, `Space` Hints & Right-Click Menu

- **Status:** done
- **Priority:** low
- **Area:** UX / Layout
- **Related:** `15-tile-shortcuts.md`

## Goal

Remove the permanently visible shortcut digits next to tool-strip icons so the left stripe stays narrow and uncluttered (`3` cells: indicator, icon, divider). Show shortcut hints only when needed: temporarily while `Space` (`tileLeader`) is active (which-key style) and via right-click (`core.Context`) menu on any tool-strip icon.

## Scope

- Slim `toolStripWidthCells` back from `4` to `3` (`▎`, icon, `│`) and remove the always-on digit drawn next to each icon in `internal/core/toolstrip.go`.
- While `c.tileLeader` is active (after pressing `Space`), temporarily show each item's `Space <n>` digit in-place on the tool strip (or as a compact hint immediately next to the divider) until the leader completes or cancels.
- Handle right-click (`m.Action == Context`) on every tool-strip item (keeping the existing `openAgentMenu` behavior for `agent`). Show a compact context menu with:
  - Item label + assigned shortcut (e.g., `Project (Space 1)`)
  - Toggle (`Open` / `Focus` / `Hide`)
  - Optional dock side actions (`Left` / `Right` / `Bottom` / `Top`)
- Keep `F1` quick reference, `:help`, and `Find Action` (`Space a`) shortcut listings unchanged.
- Optional follow-up (do not block core scope): bare-pointer hover tooltips via `tcell.MouseMotionEvents` + throttled `core.Move` in `client`/`remote`.

## Architecture Notes

- Reuse `c.tileLeader`, `c.toolStripItems`, `c.toggleToolStripItem`, and the existing context menu mechanism (`core.Context`) instead of adding parallel popup state.
- Keep `renderToolStrip` strictly allocation-free (`TestRenderDoesNotAllocate`).
- Update `internal/core/toolstrip_test.go` (and `agent_tabs_test.go` if icon rows/widths are asserted) to reflect `toolStripWidthCells = 3`, leader hints, and right-click menus.
- Update `docs/ARCHITECTURE.md` and `docs/ide.md`.

## Acceptance Criteria

- [x] Tool strip renders at `3` cells wide with no permanent shortcut digits when idle.
- [x] Pressing `Space` (`c.tileLeader == true`) reveals each icon's shortcut digit until the next key completes or cancels the leader.
- [x] Right-clicking any non-agent tool-strip icon opens a context menu showing the item name, its `Space <n>` hotkey, and working toggle/dock actions; right-clicking `agent` keeps `openAgentMenu`.
- [x] `renderToolStrip` stays zero-alloc (`TestRenderDoesNotAllocate`).
- [x] Focused tests cover idle width, leader hint display/clear, and right-click menu actions; `go test ./...` and `gofmt -l .` pass.

## Progress Log

- Slimmed `toolStripWidthCells` to 3 (`▎`, icon, `│`), removed the always-on digits in `renderToolStrip`; the `Space <n>` digit now replaces the divider cell only while `c.tileLeader` is active (which-key style, `theme.Status`). The leader is also cancelled by a mouse click (`Core.Mouse` Press) and by `FocusEditor`, so hints never linger after focus leaves a tile.
- Right-click on every non-agent icon opens a new `paletteToolStrip` menu (reuses `paletteState`/`core.Context`, no parallel popup state): title `Project (Space 1)`, state-aware toggle (`Open`/`Focus`/`Hide` via the existing show/collapse helpers) and `Dock Left/Right/Bottom/Top` via `setPanelKindSide` + open/focus. `agent` keeps `openAgentMenu`. `toggleToolStripItem` open branches now share the new `openToolStripTile` helper.
- Tests: `TestToolStripIconsSingleWidthAndFocusedStyle` updated for the 3-cell geometry; new `TestToolStripLeaderHints` (idle clean, digits while leader active, cleared by Esc and by a completing digit), `TestToolStripContextMenu` (Open/Hide/Focus, Dock Right, menu closes on activate), `TestToolStripContextMenuDBLabel`; `client.TestSessionMouse` inject x adjusted to the 3-cell strip. `go test ./...` and `gofmt -l .` pass.
- Optional follow-up (bare-pointer hover tooltips via `tcell.MouseMotionEvents`) intentionally not implemented — non-blocking per the task scope.
