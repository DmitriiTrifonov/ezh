# 23 — SpannerCG MCP Integration

- **Status:** done
- **Priority:** medium
- **Area:** Agents / MCP / ACP
- **Related:** [09 — Core API & MCP Parity](09-mcp-core-api-parity.md)

## Goal

Let ezh pass the SpannerCG MCP server (`github.com/cloudspannerecosystem/spannercg`) to ACP agents through `session/new` `mcpServers` and print a standard `mcpServers` snippet for PTY or external MCP agents via `ezh mcp config --server spannercg|all`, without ever editing another agent's configuration files.

## Scope

- Add `[spannercg]` to both `config.toml` and `.ezh.toml`:
  - `enabled` (`*bool`, disabled by default);
  - `command` (default `["spannercg", "serve", "--mcp"]`);
  - `env` (`map[string]string`);
  - `tools` (sets `SPANNERCG_MCP_TOOLS` unless explicitly present in `env`).
- Merge global and project settings with `config.ResolveSpannerCG` (project `enabled`/`command`/non-empty `tools` win; `env` maps merge with project keys winning) and validate empty `command[0]`, blank `env` keys, and unknown TOML keys.
- Extend ACP `Session.NewSessionDetailed` with variadic `acp.MCPServer` values (`name`, `command`, `args`, `env`, never `null` arrays, no `type` field).
- Pass the resolved enabled `spannercg` entry to ACP `session/new` at agent startup and re-apply the stored `a.mcpServers` on `/clear` (`clearSession`).
- Add `--server ezh|spannercg|all` to `ezh mcp config` while keeping default and `--server ezh` output byte-for-byte unchanged.
- Document the Node.js >= 22.16.0 requirement (`node:sqlite` FTS5) and `env.PATH` / absolute `command` workarounds when the default `node` is older.

## Architecture Notes

- SpannerCG is launched by the MCP consumer (the ACP agent or external agent), not by ezh itself.
- `clearSession` uses only the immutable `a.mcpServers` snapshot computed before agent publication; it does not read `s.project` or `s.opts.SpannerCG` off the session goroutine.
- ACP `mcpServers` env entries are sorted alphabetically by name for deterministic wire output.
- Keep `docs/ARCHITECTURE.md`, root `AGENTS.md`, and byte-identical `docs/AGENTS.md` + `docs/agents.md` in sync.

## Acceptance Criteria

- [x] `[spannercg]` parses and validates in `config.toml` and `.ezh.toml`, and `ResolveSpannerCG`, `MCPCommand`, and `MCPEnv` follow precedence and copy-isolation rules.
- [x] ACP `session/new` sends `mcpServers: []` when disabled and the configured `spannercg` server on initial startup and `/clear` when enabled.
- [x] `ezh mcp config --server spannercg` works without a running session and even when `enabled` is false; `--server all` includes `spannercg` only when enabled; existing output is unchanged.
- [x] Config, ACP client, server `-race` integration, and CLI tests cover the feature without flaky sleeps.
- [x] `make check` and `gofmt -l .` pass.

## Progress Log

- Implemented `[spannercg]` config + `ResolveSpannerCG` (`internal/config/config.go`), variadic ACP `mcpServers` (`internal/acp/client.go`), server `agentMCPServers` passthrough on startup and `/clear` (`internal/server/spannercg.go`, `acp.go`, `Options.SpannerCG`), and `ezh mcp config --server ezh|spannercg|all` (`cmd/ezh/main.go`).
- Tests: config defaults/TOML/merge/env/validation (`internal/config/spannercg_test.go`), ACP wire arrays and normalization (`internal/acp/client_test.go`), ACP startup + `/clear` integration including project `.ezh.toml` overrides (`internal/server/spannercg_test.go`, fake helper recording in `acp_test.go`), and CLI `--server` behavior plus byte-exact default snippet (`cmd/ezh/main_test.go`).
- Docs updated: Russian `docs/ARCHITECTURE.md`, root `AGENTS.md`, and identical `docs/AGENTS.md` / `docs/agents.md`.
- Verified: `make check`, `CGO_ENABLED=0 go test ./internal/acp ./internal/config`, `go test -race ./internal/server -run 'TestACPAgentSpannerCGMCPServers|TestACPClearPromptClearsTranscript' -count=1`, `go test -race ./internal/acp`, `make size-check` (13,818,834 bytes < 15,728,640 limit), and `gofmt -l .` all pass.
