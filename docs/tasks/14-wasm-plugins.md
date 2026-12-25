# 14 — WASM Plugin Runtime (Future)

- **Status:** todo
- **Priority:** low
- **Area:** Plugins / Architecture
- **Related:** [12 — Expanded Lua Plugin API](12-lua-plugin-api.md)

## Goal

Optionally add sandboxed WASM plugins (via pure-Go `wazero`, no CGO) as a third plugin `kind = "wasm"` alongside `lua` and `process`, as noted in `docs/ARCHITECTURE.md` section 10.3 and the roadmap ("later").

## Scope

- Gate behind a build tag (or verify binary size stays well within the 15 MiB stripped budget!).
- Support `kind = "wasm"` in `plugin.toml` pointing to a `.wasm` module inside the plugin directory.
- Define minimal host ABI mirroring the Lua `ezh.*` API (commands, keymaps, buffer read/edit/save, events, notify, panel, data storage).
- Enforce strict sandbox:
  - no arbitrary filesystem or network access (only capability-checked host functions and `Paths.Data/<name>`);
  - optional fuel/memory/execution-time limits so a runaway plugin cannot wedge the server.
- Reuse `ezh plugin add/list/rm/update/sync` and `plugins.lock`.

## Architecture Notes

- Evaluate binary size impact carefully before enabling in the default build (`make size-check` enforces <= 15 MiB stripped).
- Only start this task if there is concrete demand for non-Lua sandboxed plugins; until then, prefer task 12 (Lua API) and existing `process` plugins.
- Update `docs/ARCHITECTURE.md` (sections 10.3 and 14) and `docs/plugins.md`.

## Acceptance Criteria

- [ ] Design decision confirmed on default vs build-tag inclusion against the 15 MiB binary budget.
- [ ] `kind = "wasm"` plugins load, run sandboxed, and enforce capabilities on every host call.
- [ ] Memory/timeout limits protect the server session.
- [ ] Runs cleanly in both CGO and pure-Go (`CGO_ENABLED=0`) builds.
- [ ] Integration tests cover a minimal compiled test `.wasm` plugin and denied capabilities; `make check` and `gofmt -l .` pass.

## Progress Log

- _Not started. Deferred until there is real demand for sandboxed multi-language plugins._
