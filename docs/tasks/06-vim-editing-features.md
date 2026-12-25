# 06 — Core Vim Editing Features & Agent Undo Groups

- **Status:** todo
- **Priority:** medium
- **Area:** Editing / Vim / Select
- **Related:** [05 — Persistent Undo Tree](05-persistent-undo-tree.md)

## Goal

Fill in the remaining core editing features described in `docs/ARCHITECTURE.md` sections 4.3 and 5: macros, marks, `:s`/`:g`, Visual-Block, multicursor, and distinct undo groups for `direct`-mode agent edits.

## Scope

- **Macros:** record with `q<reg>...q`, replay with `@<reg>`, repeat last with `@@`, support counts (`5@a`).
- **Marks:** local marks (`m<a-z>`), jump (`'<reg>`, `` `<reg> ``), global/file marks (`m<A-Z>`), last-jump/back (`''`, `Ctrl-o`/`Ctrl-i` jump list).
- **Ex substitution & global:** `:s/pat/rep/[gi]`, range support (`%s`, `'<'s`, `10,20s`), confirmation flag (`c`), and `:g/pat/cmd` / `:v/pat/cmd`.
- **Visual-Block (`Ctrl-v`):** rectangular selection, `d`/`y`/`c`/`I`/`A`/`r`, mirroring `Alt`-drag block selection.
- **Multicursor:** `Ctrl-n` selects next occurrence (like `vim-visual-multi`), edit/insert/delete across all active selections via the existing Kakoune-style selection model in `internal/edit`.
- **Agent undo groups (`direct` mode):** isolate consecutive `direct`-mode edits from an agent into labeled undo groups so a single `u` reverts an agent's change cleanly (matching `ARCHITECTURE.md` section 4.3).

## Architecture Notes

- Put all editing primitives in `internal/edit` (keymap-independent selection model); `internal/vim` only translates keys for both `vim` and `select` keymaps.
- Add scenarios for every new behavior in `internal/vim/scenario_test.go` (using `|` and `«»` notation) running under both `vim` and `select` where applicable.
- Keep `TestRandomKeys` green — update the fuzzer if new modes/operators are introduced so invariants remain checked.
- Can be delivered incrementally per sub-feature.

## Acceptance Criteria

- [ ] Macros record and replay accurately (including counts and `.` interaction).
- [ ] Local and global marks plus jump list (`Ctrl-o`/`Ctrl-i`) navigate accurately across edits.
- [ ] `:s` (with ranges and flags) and `:g`/`:v` work and group edits into a single undo step.
- [ ] Visual-Block supports selection, `d`, `y`, `c`, `I`, and `A`.
- [ ] `Ctrl-n` multicursor works cleanly on the selection engine.
- [ ] `direct`-mode agent edits create distinct labeled undo groups.
- [ ] Scenarios added to `internal/vim/scenario_test.go`; `TestRandomKeys`, `make check`, and `gofmt -l .` pass.

## Progress Log

- _Not started._
