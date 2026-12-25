# 18 — Crash Recovery UI

- **Status:** todo
- **Priority:** low
- **Area:** UX / Server / Buffer
- **Related:** [05 — Persistent Undo Tree](05-persistent-undo-tree.md), [16 — General Diff View](16-general-diff-view.md)

## Goal

Surface crash recovery snapshots written to `Paths.State/recover/` (described in `docs/ARCHITECTURE.md` section 11) with a safe startup prompt so unsaved work is never silently lost or forgotten.

## Scope

- Verify/complete crash recovery snapshot writing in `Paths.State/recover/` (metadata: original path, timestamp, buffer size/hash, content).
- On session startup or `:recover`, detect recovery files belonging to the current project root.
- Show a clean interactive prompt/list letting the user choose per file:
  - **Restore** (loads recovered text into the buffer marked dirty, without overwriting disk until saved);
  - **Diff** (compare recovered snapshot against current file on disk, reusing task 16 if available);
  - **Discard** (delete the recovery snapshot);
  - **Later** (keep snapshot for next time).
- Auto-clean recovery files once the corresponding buffer is saved cleanly or explicitly discarded.

## Architecture Notes

- Scan and read `Paths.State/recover/` off the core goroutine.
- Keep all recovery files strictly inside `config.Paths.State` (`EZH_HOME`).
- Never silently overwrite the user's on-disk file during recovery.
- Update `docs/ARCHITECTURE.md` (section 11).

## Acceptance Criteria

- [ ] Startup detects orphaned recovery files for the active project and notifies/prompts the user.
- [ ] Users can restore (as dirty buffer), diff against disk, discard, or defer each snapshot.
- [ ] Saving a restored buffer removes its recovery snapshot cleanly.
- [ ] Unit/integration tests cover snapshot creation, detection, restore, and cleanup; `make check` and `gofmt -l .` pass.

## Progress Log

- _Not started._
