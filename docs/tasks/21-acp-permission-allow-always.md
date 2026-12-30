# 21 — ACP Permission Prompt: `Allow Always` / `Reject Always`

- **Status:** todo
- **Priority:** medium
- **Area:** Agents / ACP / UX
- **Related:** `09-mcp-core-api-parity.md`, `19-multi-agent-workspace.md`

## Goal

Expose `allow_always` (and optionally `reject_always`) options when an ACP agent (e.g., `opencode`) sends them in `session/request_permission`. Currently `ezh` collapses every standard permission request into a binary allow/reject prompt and hardcodes `always = false` when picking the response option.

## Root Cause

In `internal/server/acp.go` (`acpAgent.permission`, lines 1042–1057):

- `a.s.askApprovalFor(...)` only returns `(allow bool, answered bool)`.
- `pickPermission(p.Options, want, false)` hardcodes `always = false`, so `allow_always` / `reject_always` options sent by the agent are never surfaced to the user or selectable.

## Scope

- Extend the ACP approval flow (or add a dedicated choice/decision enum, e.g., `AllowOnce`, `AllowAlways`, `RejectOnce`, `RejectAlways`, or reuse `choicePermission` / `approval` UI) so the approval popup shows every standard option actually present in `p.Options` (keeping `Allow` / `Reject` working identically for callers that only have `allow_once` / `reject_once`).
- Pass the user's `always` selection to `pickPermission(p.Options, want, always)` instead of hardcoding `false`.
- Record the actual decision in the agent journal (`allowed`, `allowed-always`, `rejected`, `rejected-always`).
- Preserve existing `auto` / `semi` / `ask` permission mode handling (`autoPermissionOption`) and `IsChoicePermission` behavior.
- Keep keyboard navigation fast and consistent with the existing approval modal (`y` / `a` / `n` or arrow keys + `Enter`, `Esc` to cancel).

## Architecture Notes

- Do not break existing MCP/tool approval callers that only need binary `(allow, answered)`.
- Keep state ownership on the `core` goroutine; the ACP permission goroutine continues to block on the response channel.
- Update `docs/ARCHITECTURE.md` / agent docs if the approval modal keybindings change.

## Acceptance Criteria

- [ ] When an ACP `session/request_permission` includes `allow_always`, the user sees and can select **Allow Always** (and the server returns that `optionId` in `PermissionOutcome`).
- [ ] When `reject_always` is present, it is selectable as well (or cleanly handled with the same decision enum).
- [ ] Requests containing only `allow_once` / `reject_once` keep the compact binary prompt.
- [ ] `auto` / `semi` auto-approval and `IsChoicePermission` multi-choice prompts continue to work unchanged.
- [ ] Journal records `allowed-always` / `rejected-always` distinctly.
- [ ] Unit/server tests cover `allow_always` selection, `allow_once` fallback, and cancel (`Esc`); `go test ./...` and `gofmt -l .` pass.

## Progress Log

- _Not started._
