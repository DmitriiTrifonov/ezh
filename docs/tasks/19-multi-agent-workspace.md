# 19 — Multi-Agent Workspace, Handoffs & Optional Delegation

- **Status:** todo
- **Priority:** medium
- **Area:** Agents / MCP / Core API / UI
- **Related:** [09 — Core API & MCP Parity](09-mcp-core-api-parity.md), [11 — Git Commit Graph, Agent Session History & Worktree Review Hub](11-git-graph-agent-history.md), [16 — General Diff View](16-general-diff-view.md)

> **Note:** Do not use this task for benchmarking local models/LLMs.

## Goal

Make `ezh` a practical operating environment for multi-agent development without turning it into a heavyweight orchestration framework: start with a clear multi-agent workspace view, add human-in-the-loop handoffs and shared artifacts, and layer optional policy-gated delegation over the existing Core API / MCP bridge.

## Scope

### Phase 1 — Multi-Agent Workspace & Status View (builds on `11` and `16`)
- Add a lightweight overview of active and finished agent sessions (`pty`, `acp`, `rpc`) with optional role/label, state (`working`, `waiting`, `completed`, `failed`), linked git worktree, changed file count, and quick actions (focus, open diff, merge/cherry-pick, stop, clean up).
- Support two safe parallel workflows out of the box:
  - **Parallel investigation:** multiple read-only agents working on the same project directory without modifying files.
  - **Parallel implementation:** each editing agent isolated in its own git worktree under `Paths.State/worktrees/<session>/`.
- Precompute status rows and diff summaries off the core goroutine so rendering stays zero-alloc.

### Phase 2 — Explicit Handoffs & Shared Artifacts (Human-in-the-Loop Review Loop)
- Persist lightweight task artifacts (analysis notes, diffs, test reports) under `Paths.State/agents/artifacts/` so outputs remain inspectable after an agent exits.
- Support explicit user-triggered handoffs: send an artifact, worktree diff, or test report from one agent session to another (e.g., coder → reviewer → test runner → coder).
- Optionally attach a deterministic post-finish check (run configured tests in the agent's worktree and record the report as an artifact).

### Phase 3 — Optional Delegation via Core API & MCP
- Expose minimal, policy-gated Core API / MCP tools so any agent (not only ACP) can request helper sessions while `ezh` remains the single control plane:
  - `agent.list` / `agent_list`
  - `agent.spawn` / `agent_spawn` (read-only or isolated git worktree)
  - `agent.status` / `agent_status`
  - `agent.artifacts` / `agent_artifacts` (list/read/write shared task artifacts)
  - `worktree.diff` / `worktree_diff`
- Route every call through `rpc.Middleware` policy (`allow`/`ask`/`deny`), concurrency limits, approval queue, and the JSONL action journal (`Paths.State/agents/<id>.jsonl`).
- Track optional parent/child session links so delegated runs stay easy to inspect (and align cleanly with future ACP subagents proposals).

## Non-Goals

- Do not build an autonomous task-graph engine or custom agent-to-agent message bus upfront.
- Do not let multiple editing agents mutate the same working directory concurrently by default.
- Do not replace external agents with a built-in coding runtime.

## Architecture Notes

- Reuse existing transports (`internal/term`, `internal/acp`, `internal/pirpc`, `internal/mcp`) and server-owned worktrees, approvals, and journaling.
- Keep `internal/task` as the command/test runner unless a concrete need arises later.
- Store all worktrees and shared artifacts strictly under `config.Paths.State` (`EZH_HOME`).
- Run git/worktree operations, test checks, and disk I/O off the core goroutine.
- Keep the render path allocation-free (`TestRenderDoesNotAllocate`).
- Update `docs/ARCHITECTURE.md` and `docs/agents.md` as each phase lands.

## Acceptance Criteria

- [ ] Phase 1: Users can view active/finished agents with status, role/label, worktree, diff counts, and quick actions (focus, diff, merge, stop, clean up).
- [ ] Phase 2: Artifacts persist under `Paths.State/agents/artifacts/` and can be handed off explicitly between agent sessions (including worktree diffs and test reports).
- [ ] Phase 3: Policy-gated Core API / MCP primitives allow optional helper-session spawning (read-only or worktree-isolated) with parent/child tracking, concurrency limits, approvals, and journal logging.
- [ ] Unit/integration tests cover artifact persistence, handoffs, policy enforcement, and worktree isolation using temp `EZH_HOME`; `make check` and `gofmt -l .` pass.

## Progress Log

- _Not started._
