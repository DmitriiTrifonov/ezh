# 22 — ACP Follow-Up Queue & Steer (`cancel` + Re-Prompt)

- **Status:** todo
- **Priority:** medium
- **Area:** Agents / ACP / UX
- **Related:** `19-multi-agent-workspace.md`, `21-acp-permission-allow-always.md`

## Goal

Allow users to type and submit messages while an ACP agent (e.g., `opencode`) is busy running a `session/prompt` turn:

1. **Follow-up queue (default):** submitting while busy appends the message to a per-agent FIFO queue and automatically sends it as the next `session/prompt` as soon as the current turn completes.
2. **Steer (explicit interrupt):** an explicit action (command/keybinding) sends `session/cancel`, waits briefly for the active turn to finish cancelling, and immediately sends the new message (preserving the conversation history).

## Background

Standard ACP `session/prompt` is a single synchronous turn with no native mid-turn `steer` method (unlike `pi --mode rpc`). Both behaviors can be implemented cleanly on the `ezh` side without protocol changes.

## Scope

- Add a per-ACP-agent FIFO queue for queued follow-up messages (safe for concurrent access under the agent's mutex or owned by the session loop).
- When `Enter` submits a message while the ACP agent is busy:
  - Enqueue it as a follow-up instead of dropping/rejecting it.
  - Show a compact queued indicator in the chat tile/status line (e.g., `queued: N`, without breaking `TestRenderDoesNotAllocate`).
  - Provide a way to cancel/clear queued messages (e.g., `/queue clear` or `Esc` when appropriate) without killing the active turn.
- Add an explicit steer action (e.g., `/steer <message>` command in the chat composer, and optional `Ctrl-Enter` shortcut if supported by the terminal):
  - Calls `session/cancel` for the active turn.
  - Waits for the turn to stop (with a reasonable timeout).
  - Sends the steering message as the next `session/prompt` (ahead of any queued follow-ups).
- Ensure agent exit or session close cleanly drains/cancels queued messages without goroutine leaks or deadlocks.

## Architecture Notes

- Keep core UI state owned by the `core` goroutine; run `session/prompt` and `session/cancel` off-core in the existing ACP agent worker loop.
- Reuse existing `acp.Session.PromptDetailed` and `acp.Session.Cancel` in `internal/acp/client.go`.
- Preserve `pi --mode rpc` native behavior untouched.
- Update `docs/ARCHITECTURE.md` and user/agent docs with the queue indicator and `/steer` usage.

## Acceptance Criteria

- [ ] Sending a message while an ACP turn is active queues it and dispatches it automatically after the active turn returns.
- [ ] Queue count is visible in the chat UI/status while messages are waiting, and `render` remains allocation-free.
- [ ] `/steer <message>` cancels the active ACP turn, waits for stop, and dispatches the steering message before queued follow-ups.
- [ ] Closing/exiting the agent while messages are queued does not hang or leak goroutines.
- [ ] Tests cover: follow-up queue dispatch order, queue clear, `/steer` cancelling active turn and running before queued items, and clean shutdown; `go test ./...` and `gofmt -l .` pass.

## Progress Log

- _Not started._
