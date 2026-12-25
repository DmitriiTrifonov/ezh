# 07 — Tree-sitter Text Objects & Structural Motions

- **Status:** todo
- **Priority:** medium
- **Area:** Syntax / Editing
- **Related:** [04 — Splits, Folding & Sticky Headers](04-splits-folding-sticky.md), [06 — Vim Editing Features](06-vim-editing-features.md)

## Goal

Leverage the existing dynamically loaded tree-sitter grammars to add syntax-aware text objects and navigation motions (noted as next steps in `docs/ARCHITECTURE.md` section 5).

## Scope

- Define/bundle minimal `textobjects.scm` queries (stored under `EZH_HOME/grammars/` or fetched alongside grammars by `ezh grammar fetch`) for major languages (Go, Rust, Python, JS/TS, C/C++, Lua).
- Text objects working in both `vim` (`vaf`, `dif`, `cic`, `yap`) and `select` modes:
  - `af` / `if`: outer/inner function or method;
  - `ac` / `ic`: outer/inner class, struct, or type;
  - `aa` / `ia`: outer/inner parameter/argument;
  - `ab` / `ib` or block/conditional/loop objects where useful.
- Structural motions: `]f`/`[f` (next/prev function), `]c`/`[c` (conflict-free binding or option since `]c`/`[c` currently navigates git hunks — pick e.g. `]m`/`[m` or document clearly).
- Graceful degradation when built with `notreesitter` / `CGO_ENABLED=0` or when no grammar/query is installed (report cleanly or fall back without panicking).

## Architecture Notes

- Query the latest parsed tree off the hot render path (or via cached snapshot guarded by the existing tree-sitter mutex in `internal/syntax`).
- Keep `Line` and render paths allocation-free.
- Ensure `ezh grammar fetch` writes only under `Paths.Cache`/`Paths.Grammars`.
- Note existing `]c`/`[c` binding for git hunks — avoid breaking it silently.
- Update `docs/ARCHITECTURE.md` and `docs/ide.md`.

## Acceptance Criteria

- [ ] `af`/`if`, `ac`/`ic`, `aa`/`ia` select correct ranges across Go, Rust, Python, and TS.
- [ ] Works seamlessly under both `vim` and `select` keymaps.
- [ ] Structural motions jump between functions/types without clobbering git hunk navigation.
- [ ] Pure-Go (`notreesitter`) builds compile and fail gracefully with a clear message when queries are unavailable.
- [ ] Scenario tests cover text objects and motions; `make check` and `gofmt -l .` pass.

## Progress Log

- _Not started._
