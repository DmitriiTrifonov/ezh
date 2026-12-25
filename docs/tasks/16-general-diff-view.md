# 16 — General Diff View (Files & Branches)

- **Status:** todo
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

- [ ] `:diff <fileA> <fileB>` opens a navigable diff view (unified and side-by-side).
- [ ] `:diff <refA> <refB>` compares two git branches/commits cleanly.
- [ ] Comparing an unsaved/conflicted buffer against disk works without losing changes.
- [ ] Hunk navigation (`]h`/`[h`) and close (`q`/`Esc`) work consistently.
- [ ] Tests cover diff model, conflict comparison, and rendering; `make check` and `gofmt -l .` pass.

## Progress Log

- _Not started._
