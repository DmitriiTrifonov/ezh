# 12 — Expanded Lua Plugin API

- **Status:** todo
- **Priority:** medium
- **Area:** Plugins
- **Related:** [14 — WASM Plugins](14-wasm-plugins.md)

## Goal

Extend the capability-checked Lua plugin host (`internal/plugin`) with the remaining API hooks explicitly noted in `docs/ARCHITECTURE.md` section 10.4.

## Scope

- **Search Everywhere sources:** allow plugins to register custom providers (with a dedicated capability, e.g., `search.source`) that contribute items and selection handlers to `Space Space`.
- **Language & LSP registration:** allow plugins to declare file extensions, root markers, `language_id`, and LSP commands (`language.register`) without overriding user-explicit `config.toml` entries unless opted in.
- **Grammar registration:** allow plugins to point to tree-sitter grammar paths inside their plugin/data directories (`grammar.register`, strictly checked to stay inside `EZH_HOME`).
- **Custom MCP tools:** allow plugins to register MCP tool definitions and handlers exposed through `ezh mcp` (`mcp.tool`), respecting agent policy middleware.
- Keep manifest validation strict: add the new capability names to the allowlist, keep unknown fields/capabilities as errors, and ensure capability confirmation during `ezh plugin add/update` displays them.

## Architecture Notes

- Preserve single-goroutine Lua execution and keep callbacks from blocking the core loop (`Session.run` / `Session.call`).
- Enforce `EZH_HOME` path confinement on any grammar/file path registered by a plugin.
- Clean up all plugin registrations if `init.lua` fails or the plugin is unloaded (matching `agent.Unregister` for presets).
- Update `docs/ARCHITECTURE.md` (section 10.4) and `docs/plugins.md`.

## Acceptance Criteria

- [ ] Lua plugins can contribute Search Everywhere items under a capability check.
- [ ] Lua plugins can register language/LSP definitions with explicit precedence rules.
- [ ] Lua plugins can register grammars strictly confined within `EZH_HOME`.
- [ ] Lua plugins can expose MCP tools gated by the agent policy middleware.
- [ ] Failed plugin init cleanly rolls back registrations.
- [ ] Tests cover each capability (allowed vs denied), rollback, and `ezh plugin` manifest validation; `make check` and `gofmt -l .` pass.

## Progress Log

- _Not started._
