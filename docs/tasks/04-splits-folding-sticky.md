# 04 — Horizontal Splits, Code Folding & Sticky Headers

- **Status:** todo
- **Priority:** medium
- **Area:** IDE / Layout / Syntax
- **Related:** [03 — Structure & Breadcrumbs](03-structure-breadcrumbs.md), [07 — Tree-sitter Text Objects](07-treesitter-text-objects.md)

## Goal

Complete the editor viewport layout toolkit with horizontal splits, collapsible code folding, and sticky scope headers.

## Scope

### Horizontal Splits
- Add `:split [file]` (`:sp`) and `Ctrl-w s`, complementing existing `:vsplit`.
- Support directional focus navigation (`Ctrl-w h/j/k/l`, `Ctrl-w w`), closing (`Ctrl-w c` / `:only`), and mouse drag resizing of horizontal split dividers.
- Generalize split tree representation cleanly if needed (currently vertical splits in `internal/core/split.go`).

### Code Folding
- Compute fold ranges off the core goroutine from LSP `textDocument/foldingRange` (checking server capability) and/or tree-sitter queries (with simple indentation fallback when neither is available).
- Commands & keys: `za` (toggle), `zo`/`zc` (open/close), `zR`/`zM` (open/close all), clickable fold markers in the gutter (`▾`/`▸`).
- Keep cursor movement, scrolling, mouse hit-testing, soft wrap, git gutter, diagnostics, and breakpoints consistent with hidden lines.

### Sticky Headers (Scroll Context)
- Optionally pin 1–3 enclosing scope header lines (function/class/block) at the top of the editor viewport as the user scrolls down.
- Toggle via `[editor] sticky_headers` / `:set stickyheaders`.
- Click a sticky line to jump to that scope's start.

## Architecture Notes

- All fold/scope computation runs off the core goroutine (`syntax` / `lsp` workers) and installs immutable range snapshots keyed by buffer version.
- Fold/sticky rendering must remain zero-alloc per frame.
- Each sub-feature can be implemented in its own focused commit/PR if preferred.
- Update `docs/ARCHITECTURE.md` and `docs/ide.md`.

## Acceptance Criteria

- [ ] Horizontal splits (`:split`, `Ctrl-w s/j/k`) work alongside vertical splits, including mouse resizing and independent scroll.
- [ ] Code folding toggles single and all ranges accurately via keyboard and gutter clicks.
- [ ] Cursor navigation, search, diagnostics, and breakpoints behave properly around folded blocks.
- [ ] Sticky headers track enclosing scopes without flickering or allocating per frame.
- [ ] `TestRenderDoesNotAllocate` and `TestRandomKeys` pass; `make check` and `gofmt -l .` pass.

## Progress Log

- _Not started._
