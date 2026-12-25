# 03 — Structure / Outline Tile & Breadcrumbs

- **Status:** todo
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

- [ ] `:tile structure` opens a docked outline tile with expand/collapse and jump-to-symbol.
- [ ] Tool strip icon, collapsed chip, and layout persistence work like other tiles.
- [ ] Active symbol tracks the cursor without lagging typing.
- [ ] Breadcrumbs display the current file/symbol hierarchy and can be toggled on/off.
- [ ] Render path stays allocation-free.
- [ ] Tests cover symbol tree flattening, cursor tracking, and rendering; `make check` and `gofmt -l .` pass.

## Progress Log

- _Not started._
