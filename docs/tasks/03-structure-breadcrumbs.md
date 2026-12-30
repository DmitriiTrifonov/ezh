# 03 — Structure / Outline Tile & Breadcrumbs

- **Status:** done
- **Priority:** high
- **Area:** IDE / LSP / UI
- **Related:** [04 — Horizontal Splits, Folding & Sticky Headers](04-splits-folding-sticky.md)

## Goal

Add a docked `Structure` tool window (already pictured in `docs/ARCHITECTURE.md` section 7) and a breadcrumbs bar showing the enclosing symbol path for the active buffer.

## Scope

- New tile kind `panelStructure` (`:tile structure [left|right|top|bottom]`, default side configurable in `[editor.tiles] structure`, icon in the left tool strip).
- Reuse existing LSP `LSPDocumentSymbols` hierarchical data (`parseSymbols`) when available; consider a tree-sitter fallback for files without a running LSP.
- Tree view features:
  - expand/collapse containers (structs, classes, namespaces, modules);
  - filter/search inside the outline;
  - `Enter` or click jumps to the symbol;
  - highlight the symbol containing the current editor cursor (follow-cursor mode);
  - icons/kind tags (func, method, type, const, field).
- Optional single-line breadcrumbs bar above the editor pane (`path/to/file › Type › Method`), clickable to navigate parent path or open symbol picker; toggleable via `[editor] breadcrumbs` / `:set breadcrumbs`.
- Persist tile visibility/side in workspace layout (`state/layouts/<hash>.json`).

## Architecture Notes

- Follow the M11 tile contract (`core.terminalState` / `panelState` kind, status bar with `×`, collapsed chip, `F10`/`Ctrl-q` actions).
- Refresh symbols off the core goroutine via the coalescing background LSP queue (`lsp.bgReqs`), dropping stale buffer versions.
- Precompute flattened visible rows on symbol/fold/buffer updates so `render` stays zero-alloc.
- Update `docs/ARCHITECTURE.md` and `docs/ide.md`.

## Acceptance Criteria

- [x] `:tile structure` opens a docked outline tile with expand/collapse and jump-to-symbol.
- [x] Tool strip icon, collapsed chip, and layout persistence work like other tiles.
- [x] Active symbol tracks the cursor without lagging typing.
- [x] Breadcrumbs display the current file/symbol hierarchy and can be toggled on/off.
- [x] Render path stays allocation-free.
- [x] Tests cover symbol tree flattening, cursor tracking, and rendering; `make check` and `gofmt -l .` pass.

## Progress Log

- Implemented: `panelStructure` tile (`internal/core/structure.go`), `LSPStructureSymbols` request drained by `internal/server/lsp.go` through the coalescing background LSP queue, tree built from the flat pre-order `documentSymbol` list (Container stack), collapsed map, `/` filter, follow-cursor tracking, zero-alloc render; breadcrumbs bar with clickable segments (`[editor] breadcrumbs`, `:set breadcrumbs|nobreadcrumbs`), off in splits; tool strip icon `≣` (hotkey `2`), `Space 2`, `:tile structure [side]`, `[editor.tiles] structure` (default `left`), layout persistence; help/Find Action entries.
- Tree-sitter fallback skipped: the spec says "consider"; symbols come from LSP only, matching the existing `Space o` outline.
- Tests: `internal/core/structure_test.go` (flattening, collapse/parent, filter, jump, cursor tracking, stale path/version drop, no-alloc render, layout persistence, side config, breadcrumbs toggle/click, tile mouse); config coverage in `internal/config/config_test.go`.

## Implementation

- `internal/core/structure.go`: tile state (`structureState`), tree/row rebuilds off the render path, keys (`j`/`k`/`PgDn`/`PgUp`, `Enter` jump, `l`/`Tab` toggle, `h` parent, `/` filter, `r` refresh, `q` hide), mouse (row click jumps, marker column toggles), breadcrumb segments + hit ranges rebuilt on symbol/cursor/tab/width change.
- `internal/core/lsp.go`: new `LSPStructureSymbols` kind; `documentSwitched` refreshes when the tile is open or breadcrumbs are on; completion/signature popups shift by the breadcrumb row.
- `internal/server/lsp.go`: drains `LSPStructureSymbols` → `DocumentSymbols` → `core.ShowStructureSymbols` with raw 0-based ranges; errors swallowed (optional request).
- `internal/core/core.go`, `render.go`, `mouse.go`, `terminal.go`, `toolstrip.go`, `layout_state.go`, `tile_shortcuts.go`, `help.go`, `palette.go`: tile plumbing, `≣` tool-strip item (hotkey `2`), `Space 2`, breadcrumb row in `textRows`/`hit`/popups, `:set breadcrumbs|nobreadcrumbs`, layout persistence.
- `internal/config/config.go`: `[editor] breadcrumbs` (default false), `[editor.tiles] structure` (default left) with validation.
