# 21 — ACP Permission Prompt: `Allow Always` / `Reject Always`

- **Status:** done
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

- [x] When an ACP `session/request_permission` includes `allow_always`, the user sees and can select **Allow Always** (and the server returns that `optionId` in `PermissionOutcome`).
- [x] When `reject_always` is present, it is selectable as well (or cleanly handled with the same decision enum).
- [x] Requests containing only `allow_once` / `reject_once` keep the compact binary prompt.
- [x] `auto` / `semi` auto-approval and `IsChoicePermission` multi-choice prompts continue to work unchanged.
- [x] Journal records `allowed-always` / `rejected-always` distinctly.
- [x] Unit/server tests cover `allow_always` selection, `allow_once` fallback, and cancel (`Esc`); `go test ./...` and `gofmt -l .` pass.

## Progress Log

- `internal/server/acp.go`: `acpPermissionChoices` lists the standard options of a request (canonical order `allow_once`, `allow_always`, `reject_once`, `reject_always`) and returns nil unless an `*_always` option is present, so binary requests keep the compact prompt. `acpAgent.permission` queues the choices through the new `Session.askACPPermissionFor`, maps the answer to `pickPermission(p.Options, want, preferAlways)` instead of hardcoding `always = false`, and journals the result derived from the chosen option's kind (`permissionResult`: `allowed` / `allowed-always` / `rejected` / `rejected-always`). `auto`/`semi` (`autoPermissionOption`) and `IsChoicePermission` routing are untouched.
- `internal/server/policy.go`: approval entries carry `options []core.ApprovalOption` and answer through `approvalAnswer{allow, option}`; `askApprovalFor` keeps its binary `(allow, answered)` signature for the MCP policy guard, `resolveApproval` additionally receives the chosen option value, and `pendingApprovals` forwards the options to the editor.
- `internal/core/approval.go`: `ApprovalInfo.Options` + `ApprovalOption{Value, Label}` with the decision-value constants (`ApprovalAllowOnce` …); `SetApprovals` prebuilds a numbered hint line per entry (`1 Allow once · 2 Allow always · …`, render stays allocation-free), `renderApprovals` draws it under the selected entry with a `1-9 pick option` footer, and number keys `1`–`9` decide the selected request with the matching option (`y`/`n`/`a`/`s`/`Esc` keep their meanings). `TakeApprovalDecision` additionally returns the chosen option value.
- Tests: `TestACPPermissionAllowAlwaysChoice` (digit selects `allow_always`, frame shows every option, journal `[allowed-always]`), `TestACPPermissionRejectAlwaysAndOnceFallback` (digit `reject_always`, `y` → `allow_once` fallback, `Esc` → `reject_once`), `TestACPPermissionBinaryPromptStaysCompact` (no choices queued, `[allowed]`), `TestACPPermissionEscWithoutRejectOptionCancels` (`cancelled` outcome); core `TestApprovalChoiceKeys` and `TestApprovalChoiceHintRendered` cover the modal keys and hint/footer rendering. `go test ./...` and `gofmt -l .` pass.
- Docs: `docs/ARCHITECTURE.md` (M6 approvals paragraph, permission-mode section, detach queue paragraph) and `internal/core/help.go` updated for the numbered choices.
