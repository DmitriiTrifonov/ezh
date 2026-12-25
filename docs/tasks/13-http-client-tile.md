# 13 — Lightweight HTTP Client Tile

- **Status:** todo
- **Priority:** low
- **Area:** IDE / Tool Windows
- **Related:** None

## Goal

Add a docked `.http` / REST request runner tile wrapping `curl` (mirroring the zero-dependency CLI approach used by `internal/db` and `internal/git`).

## Scope

- Parse `.http` files (sections separated by `###`, HTTP method + URL, headers, optional request body, simple `{{var}}` environment placeholders from `.ezh.toml` or env).
- Gutter `▶` run button on each request block (reusing the test-runner gutter pattern from `internal/core/test_ui.go`), plus `:http run` / `:http cancel` / `:tile http`.
- Execute `curl` off the core goroutine (`internal/httpc` + `internal/server/http.go`):
  - pass headers/body cleanly via stdin/args (never through a shell);
  - support request timeout, cancellation, and response size cap;
  - capture status line, duration, response headers, and body (pretty-print JSON if valid).
- Display results in a docked `panelHTTP` tile (status, headers, body, copy-as-curl action, history in `Paths.State/http/history.jsonl`).
- Avoid storing secrets directly in history or configs (prefer env vars).

## Architecture Notes

- Mirror `internal/db` architecture: new `internal/httpc` package, `core.HTTPRequest` drained off-core, monotonic sequence numbers to drop stale responses, zero-alloc tile rendering.
- No new Go dependencies; keep binary within the 15 MiB budget.
- Update `docs/ARCHITECTURE.md` and add `docs/http.md` if shipped.

## Acceptance Criteria

- [ ] Parses multi-request `.http` files with headers, bodies, and `{{env}}` variables.
- [ ] Runs requests via `curl` without shell invocation, with cancel/timeout support.
- [ ] Response tile displays status, timing, headers, and formatted JSON body without allocating per frame.
- [ ] Copy-as-curl copies the equivalent command to clipboard / `+` register.
- [ ] Tests use fake `curl` scripts (and optional real test behind an env flag); `make check` and `gofmt -l .` pass.

## Progress Log

- _Not started._
