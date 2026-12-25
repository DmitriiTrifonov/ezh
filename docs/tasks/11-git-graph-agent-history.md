# 11 — Git Commit Graph, Agent Session History & Worktree Review Hub

- **Status:** todo
- **Priority:** medium
- **Area:** Git / Agents / Chat
- **Related:** [09 — Core API & MCP Parity](09-mcp-core-api-parity.md), [16 — General Diff View](16-general-diff-view.md)

## Goal

Improve visibility and continuity for both git history and long-running AI agent workflows across restarts and parallel worktrees.

## Scope

### Git Commit Graph
- Render an ASCII/Unicode branch-and-merge graph in the `Log` view of the Git tile (`*`, `|`, `/`, `\`, with color per lane and branch/tag refs).
- Keep parsing and lane layout off the core goroutine (`internal/git` + `internal/server/git.go`).

### Persisted ACP / Pi RPC Chat History
- Persist transcripts and metadata (agent kind, preset/command, session id, `cwd`, timestamp) under `Paths.State/agents/chats/` so users can browse and reopen past conversations after restart.
- Support resuming an agent session when the underlying protocol allows it (otherwise reopen as read-only transcript with a "continue in new session" action).
- Prune old transcripts with a configurable retention cap.

### Multi-Worktree Agent Review Hub
- Show a unified overview of active/finished agent worktrees under `Paths.State/worktrees/<session>/` (branch name, status, changed file count, ahead/behind vs base).
- Quick actions: inspect diff against base branch, open worktree file, cherry-pick/merge branch into main working copy, or clean up finished worktree.

## Architecture Notes

- All git commands and disk I/O run outside the core goroutine.
- Write chat histories and worktrees strictly under `config.Paths.State` (`EZH_HOME`).
- Precompute graph lanes and row strings so rendering stays zero-alloc.
- Update `docs/ARCHITECTURE.md`, `docs/git.md`, `docs/acp.md`, and `docs/pi-rpc.md`.

## Acceptance Criteria

- [ ] Git `Log` displays a readable branch/merge graph with refs without allocating per frame.
- [ ] ACP/Pi RPC transcripts persist to `Paths.State/agents/chats/` and can be browsed/reopened after session restart.
- [ ] Worktree review hub lists agent worktrees with diff counts and actions to diff, merge, or remove them.
- [ ] Unit/integration tests cover graph lane layout, transcript persistence, and worktree actions; `make check` and `gofmt -l .` pass.

## Progress Log

- _Not started._
