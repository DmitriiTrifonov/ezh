# 08 — Editor Quality-of-Life Features

- **Status:** todo
- **Priority:** low
- **Area:** Editor / UI
- **Related:** [02 — Themes](02-themes.md), [17 — Settings UI](17-settings-ui.md)

## Goal

Add high-value small editor ergonomics that make daily editing feel polished and complete.

## Scope

- **Relative line numbers:** `:set relativenumber` / `:set norelativenumber` (and hybrid mode showing absolute number on the cursor line); config `[editor] relative_numbers`.
- **Bracket matching:** highlight matching `()`, `[]`, `{}` pair around the cursor and support `%` jump in Normal/Visual modes.
- **Surround operations:** add/change/delete surrounding delimiters (e.g., `ysiw"`, `cs"'`, `ds(`) on top of `internal/edit`.
- **Whitespace & ruler:** optional visible whitespace characters (`:set list` / `editor.show_whitespace`) and vertical column guide (`:set colorcolumn=100` / `editor.color_column`).
- **Command & search history:** persist and browse `:` command and `/` search history with `Up`/`Down` (filtered by prefix), stored under `Paths.State/history.json`.

## Architecture Notes

- All visual indicators (`relativenumber`, bracket highlight, whitespace, colorcolumn) must keep the render path allocation-free (`TestRenderDoesNotAllocate`).
- Persist history asynchronously/atomically inside `EZH_HOME` (`config.Paths.State`).
- Surround operations live in `internal/edit` with scenarios in `internal/vim/scenario_test.go` for both `vim` and `select`.
- Update `docs/ARCHITECTURE.md` and `docs/ide.md`.

## Acceptance Criteria

- [ ] Hybrid/relative line numbers render correctly with soft wrap and folding.
- [ ] Matching brackets highlight around cursor and `%` jumps between pairs (skipping strings/comments where syntax spans are available, or simple scan fallback).
- [ ] Surround add/change/delete work and pass scenario tests in both keymaps.
- [ ] Whitespace rendering and `colorcolumn` toggle cleanly and persist if configured.
- [ ] Command and search history navigate with `Up`/`Down` (with prefix matching) and persist across restarts.
- [ ] `TestRenderDoesNotAllocate`, `TestRandomKeys`, `make check`, and `gofmt -l .` pass.

## Progress Log

- _Not started._
