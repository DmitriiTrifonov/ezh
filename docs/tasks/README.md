# ezh Backlog & Progress Tracker

Master index for planned post-M12 features and improvements. Each task has its own specification file under `docs/tasks/`.

> **Status legend:** `todo` · `in progress` · `blocked` · `done` · `deferred`
>
> Update both the task file (`Status`, checkboxes, and `Progress Log`) and this table whenever work moves forward.

## Summary

- **Total tasks:** 24
- **Done:** 8 / 24 (`03`, `15`, `16`, `20`, `21`, `22`, `23`, `24`)
- **In progress:** 0
- **High priority:** 4 (`01`, `02`, `03`, `09`)
- **Medium priority:** 12 (`04`, `05`, `06`, `07`, `11`, `12`, `16`, `19`, `21`, `22`, `23`, `24`)
- **Low priority:** 8 (`08`, `10`, `13`, `14`, `15`, `17`, `18`, `20`)

## Task Board

### 1. High-Impact IDE Layer

| Done | ID | Task | Priority | Area | Status | Depends / Related |
| :---: | :---: | :--- | :---: | :--- | :---: | :--- |
| [ ] | 01 | [Project-Wide Search & Replace](01-project-search-replace.md) | high | IDE / Search / Core API | `todo` | feeds `09` |
| [ ] | 02 | [Configurable Themes](02-themes.md) | high | UI / Config | `todo` | related `17` |
| [x] | 03 | [Structure / Outline Tile & Breadcrumbs](03-structure-breadcrumbs.md) | high | IDE / LSP / UI | `done` | related `04` |
| [ ] | 04 | [Horizontal Splits, Code Folding & Sticky Headers](04-splits-folding-sticky.md) | medium | IDE / Layout / Syntax | `todo` | related `03`, `07` |

### 2. Editor & Vim Layer

| Done | ID | Task | Priority | Area | Status | Depends / Related |
| :---: | :---: | :--- | :---: | :--- | :---: | :--- |
| [ ] | 05 | [Persistent Branching Undo Tree](05-persistent-undo-tree.md) | medium | Editor / Buffer | `todo` | related `06` |
| [ ] | 06 | [Core Vim Editing Features & Agent Undo Groups](06-vim-editing-features.md) | medium | Editing / Vim / Select | `todo` | related `05` |
| [ ] | 07 | [Tree-sitter Text Objects & Structural Motions](07-treesitter-text-objects.md) | medium | Syntax / Editing | `todo` | related `04`, `06` |
| [ ] | 08 | [Editor Quality-of-Life Features](08-editor-qol.md) | low | Editor / UI | `todo` | related `02`, `17` |

### 3. Agents, MCP & Core API

| Done | ID | Task | Priority | Area | Status | Depends / Related |
| :---: | :---: | :--- | :---: | :--- | :---: | :--- |
| [ ] | 09 | [Core API & MCP Parity](09-mcp-core-api-parity.md) | high | Agents / MCP / Core API | `todo` | `search_text` uses `01` |
| [ ] | 10 | [Per-Client UI State (True Multi-Client)](10-multi-client-ui.md) | low | Server / Client / Core | `todo` | — |
| [ ] | 11 | [Git Commit Graph, Agent Session History & Worktree Review Hub](11-git-graph-agent-history.md) | medium | Git / Agents / Chat | `todo` | related `09`, `16`, `19` |
| [ ] | 19 | [Multi-Agent Workspace, Handoffs & Optional Delegation](19-multi-agent-workspace.md) | medium | Agents / MCP / Core API / UI | `todo` | related `09`, `11`, `16`; skip for local model benchmarks |
| [x] | 23 | [SpannerCG MCP Integration](23-spannercg.md) | medium | Agents / MCP / ACP | `done` | related `09` |
| [x] | 24 | [Shared MCP Subsystem](24-shared-mcp.md) | medium | Agents / MCP / Config / ACP | `done` | related `23`, `09`, `19`; Stage 2 proxy deferred |

### 4. Extensibility & Ecosystem

| Done | ID | Task | Priority | Area | Status | Depends / Related |
| :---: | :---: | :--- | :---: | :--- | :---: | :--- |
| [ ] | 12 | [Expanded Lua Plugin API](12-lua-plugin-api.md) | medium | Plugins | `todo` | related `14` |
| [ ] | 13 | [Lightweight HTTP Client Tile](13-http-client-tile.md) | low | IDE / Tool Windows | `todo` | — |
| [ ] | 14 | [WASM Plugin Runtime (Future)](14-wasm-plugins.md) | low | Plugins / Architecture | `todo` | deferred until needed |

### 5. UX Polish

| Done | ID | Task | Priority | Area | Status | Depends / Related |
| :---: | :---: | :--- | :---: | :--- | :---: | :--- |
| [x] | 15 | [Tool Window Quick Shortcuts (`Space 1..9`)](15-tile-shortcuts.md) | low | UX / Layout | `done` | — |
| [x] | 16 | [General Diff View (Files & Branches)](16-general-diff-view.md) | medium | UX / Git / Editor | `done` | related `11` |
| [ ] | 17 | [Settings UI & Config Quick Toggles](17-settings-ui.md) | low | UX / Config | `todo` | related `02`, `08` |
| [ ] | 18 | [Crash Recovery UI](18-crash-recovery.md) | low | UX / Server / Buffer | `todo` | related `05`, `16` |
| [x] | 20 | [Tool-Strip Clean Icons, `Space` Hints & Right-Click Menu](20-toolstrip-hints-and-tooltips.md) | low | UX / Layout | `done` | related `15` |
| [x] | 21 | [ACP Permission Prompt: `Allow Always` / `Reject Always`](21-acp-permission-allow-always.md) | medium | Agents / ACP / UX | `done` | related `09`, `19` |
| [x] | 22 | [ACP Follow-Up Queue & Steer (`cancel` + Re-Prompt)](22-acp-queue-and-steer.md) | medium | Agents / ACP / UX | `done` | related `19`, `21` |

## Recommended Execution Order

1. **Quick high-value wins:** `01` (live grep + search worker) → `09` (MCP parity for DB, search, git, LSP) → `02` (themes) → `03` (Structure tile & breadcrumbs).
2. **Core workflow depth:** `16` (general diff view) → `11` (git graph, chat history, worktree hub) → `19` (multi-agent workspace, handoffs & optional delegation) → `06` (vim features & agent undo groups) → `05` (persistent undo tree).
3. **Syntax & layout:** `04` (horizontal splits, folding, sticky headers) → `07` (tree-sitter text objects).
4. **Extensibility & polish:** `12` (Lua plugin API) → `08` (editor QoL) → `15` (`Space 1..9`) → `17` (settings UI) → `18` (crash recovery) → `13` (HTTP client).
5. **Longer-term / conditional:** `10` (multi-client UI state) and `14` (WASM plugins, only if demand arises).

## Global Rules Reminder (for every task)

- Keep editor state owned by the `core` goroutine; run CLIs, LSP, I/O, and parsing off-core.
- Keep the render path allocation-free (`TestRenderDoesNotAllocate`).
- Write only under `config.Paths` (`EZH_HOME`) — no XDG dirs or global installs.
- Stay within the 15 MiB stripped binary size budget (`make size-check`).
- Add `internal/vim/scenario_test.go` cases for editing behavior and keep `TestRandomKeys` green.
- Update `docs/ARCHITECTURE.md` (and relevant user docs) whenever design decisions or features change.
- Run `make check` and `gofmt -l .` before marking a task `done`.
