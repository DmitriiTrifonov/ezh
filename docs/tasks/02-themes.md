# 02 — Configurable Themes

- **Status:** todo
- **Priority:** high
- **Area:** UI / Config
- **Related:** [17 — Settings UI](17-settings-ui.md)

## Goal

Replace the single hardcoded `ui.DefaultTheme()` with selectable built-in dark/light themes and user-defined TOML themes stored inside `EZH_HOME`.

## Scope

- Define a TOML schema for theme colors and attributes (syntax tokens, UI chrome, status bar, gutter, git markers, diagnostics, diffs, markdown preview, chat).
- Ship a small set of built-in themes (e.g., default dark, high-contrast dark, light).
- Load custom themes from `$EZH_HOME/config/themes/<name>.toml`.
- Add `[editor] theme = "<name>"` to `config.toml`.
- Runtime switching via `:theme [name]` (with palette preview/picker) and persisting the selection atomically to `config.toml` (matching how `wrap` and `mouse_scroll` are saved).
- Keep fallback behavior clean when a terminal has limited color support or when a custom theme omits optional keys (inherit from base/default).

## Architecture Notes

- Extend `internal/ui/theme.go` and `internal/config/config.go`; keep `ui.Theme` as a value struct so the render path remains zero-alloc.
- Validate theme files strictly so unknown keys warn or fail clearly instead of silently miscoloring the UI.
- Only read/write under `config.Paths` (`EZH_HOME`).
- Update `docs/ARCHITECTURE.md` and `docs/ide.md`.

## Acceptance Criteria

- [ ] Built-in dark and light themes are selectable via config and `:theme`.
- [ ] Custom TOML themes load from `$EZH_HOME/config/themes/`.
- [ ] Missing keys inherit from the base theme cleanly.
- [ ] Switching themes updates all panes, tiles, markdown preview, and ACP/Pi chat immediately.
- [ ] `TestRenderDoesNotAllocate` stays green.
- [ ] Tests cover TOML parsing, fallback inheritance, and runtime switching; `make check` and `gofmt -l .` pass.

## Progress Log

- _Not started._
