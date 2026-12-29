# 16 — General Diff View (Files & Branches)

- **Status:** done
- **Priority:** medium
- **Area:** UX / Git / Editor
- **Related:** [11 — Git Commit Graph, Agent History & Worktree Review Hub](11-git-graph-agent-history.md)

## Goal

Provide a reusable diff view for comparing arbitrary pairs of files, buffers, or git refs (not limited to agent diff review or single-file commit diffs).

## Scope

- Commands:
  - `:diff <fileA> <fileB>` — compare two files side-by-side or unified;
  - `:diff [refA] [refB]` — compare git refs/branches (defaulting to worktree vs `HEAD` or current branch vs base);
  - `:diffthis` / compare active buffer with saved file on disk (especially useful during external-edit conflicts!).
- Reuse or generalize the existing rendering/hunk navigation from `internal/core/review.go` and `internal/core/git_ui.go`:
  - `]h`/`[h` jump between hunks;
  - toggle unified vs side-by-side view;
  - syntax-highlighted lines where cached spans exist;
  - optional hunk copy/apply when comparing writable buffers.
- Allow opening from the Git tile (e.g., right-click branch → `Compare with current`) and from the Project tree.

## Architecture Notes

- Compute diffs off the core goroutine when invoking git or reading large files from disk.
- Keep diff rendering zero-alloc in steady state.
- Avoid duplicating logic with `internal/core/review.go` and `internal/merge`.
- Update `docs/ARCHITECTURE.md` and `docs/git.md`.

## Acceptance Criteria

- [x] `:diff <fileA> <fileB>` opens a navigable diff view (unified and side-by-side).
- [x] `:diff <refA> <refB>` compares two git branches/commits cleanly.
- [x] Comparing an unsaved/conflicted buffer against disk works without losing changes.
- [x] Hunk navigation (`]h`/`[h`) and close (`q`/`Esc`) work consistently.
- [x] Tests cover diff model, conflict comparison, and rendering; `make check` and `gofmt -l .` pass.

## Progress Log

- Implemented the general diff view as a new `reviewDiff` kind in `internal/core/diff.go`,
  reusing the review overlay, hunk model (`changesetHunk`) and rendering path from
  `internal/core/review.go` instead of duplicating them.
- `:diff <fileA> <fileB>` compares two files on disk; `:diff [refA] [refB]` compares git
  refs (no args → worktree vs `HEAD`, one arg → that ref vs the worktree); `:diffthis`
  compares the active buffer with the file on disk. File/buffer diffs work without a repo.
- Diffs are computed off the core goroutine: new `GitDiffFiles`/`GitDiffRefs`/`GitDiffBuffer`
  request kinds are handled by `internal/server/git.go` (`git.Repo.DiffRefs`, file reads and
  `core.UnifiedDiffLines`), which calls back `SetDiffView` on the core loop.
- Keys: `]h`/`[h` (and `]`/`[`) hunk navigation, `Tab`/`v` unified↔side-by-side toggle,
  `j`/`k`/`PgUp`/`PgDn` scroll, `q`/`Esc` close, `Ctrl-q d` detach. Side-by-side rows are
  paired once at open time; rendering stays allocation-free.
- Opened from the git tile branch context («Compare with <current>») and the project tree
  («Diff with HEAD»); documented in `docs/ARCHITECTURE.md` §9, `docs/git.md` and `:help`.
- Tests: `internal/core/diff_test.go` (diff model, `:diff` parsing, `:diffthis` leaves the
  buffer/disk untouched, hunk nav, toggle, close, zero-alloc render), `internal/git`
  `TestDiffRefs`, and `internal/server/diff_test.go` (end-to-end through the real socket).
- Deferred (optional in scope, not in acceptance criteria): syntax-highlighted diff lines
  (the existing changeset review also colours by prefix only) and hunk copy/apply, which is
  ambiguous when comparing arbitrary refs/files rather than a writable buffer.
