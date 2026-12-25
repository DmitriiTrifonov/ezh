# 17 — Settings UI & Config Quick Toggles

- **Status:** todo
- **Priority:** low
- **Area:** UX / Config
- **Related:** [02 — Configurable Themes](02-themes.md), [08 — Editor QoL](08-editor-qol.md)

## Goal

Make viewing and changing `config.toml` options effortless from inside `ezh`, building on the atomic config-writing helper already used for `wrap` and `mouse_scroll`.

## Scope

- Dedicated `:settings` view/modal (or searchable palette category in `Space a` / `Space Space`) listing key `[editor]`, `[agents]`, and `[remote]` options with current values, descriptions, and source (default / `config.toml` / `.ezh.toml`).
- Inline toggle/edit controls:
  - booleans (`line_numbers`, `relative_numbers`, `wrap`, `break_indent`, `inlay_hints`, `mouse`, `tool_strip`, `breadcrumbs`, `sticky_headers`);
  - enums (`keys`, `wrap_mode`, `mouse_scroll`, `theme`, `agents.acp.permissions`);
  - numeric/string inputs (`tab_width`, `scroll_off`, `color_column`).
- Persist changes atomically to `$EZH_HOME/config/config.toml` preserving comments and unrelated sections (never silently overriding `.ezh.toml` security boundaries like `agents.acp.permissions`).
- Apply runtime-changeable options immediately without restarting the session; flag options that require restart.

## Architecture Notes

- Reuse the existing comment-preserving atomic TOML updater in `internal/config`.
- Write strictly inside `config.Paths.Config` (`EZH_HOME`).
- Keep rendering zero-alloc.
- Update `docs/ARCHITECTURE.md` and `docs/ide.md`.

## Acceptance Criteria

- [ ] `:settings` lists current settings with descriptions and allows searching/filtering.
- [ ] Toggling or editing a setting applies immediately where supported and persists atomically to `config.toml` without stripping comments.
- [ ] Invalid numeric/enum values are rejected with a clear inline error.
- [ ] Tests cover TOML round-tripping, validation, and runtime application; `make check` and `gofmt -l .` pass.

## Progress Log

- _Not started._
