# Agents, MCP, ACP and tasks

## MCP bridge

To let Kimi Code access the editor, print the MCP configuration for the running session:

```sh
bin/ezh mcp config --session myproj
```

Merge the printed `mcpServers` entry into `~/.kimi-code/mcp.json` (or `$KIMI_CODE_HOME/mcp.json`). ezh never modifies Kimi's configuration. Start a new Kimi session after changing this file.

For Antigravity CLI, ask ezh for the ready-to-run registration command (`--client agy` is an alias):

```sh
bin/ezh mcp config --session myproj --client antigravity
```

It prints `agy mcp add ezh -- ezh mcp --session myproj --agent antigravity`; run it, and Antigravity stores the server in `~/.gemini/config/mcp_config.json`. A workspace can use `.agents/mcp_config.json` with the same `mcpServers` entry instead. ezh never edits Antigravity's configuration itself.

The bridge exposes `session_info`, `buffer_list`/`buffer_read`/`buffer_edit`/`buffer_save`, `ui_reveal`/`ui_notify`/`ui_ask`, `diagnostics_get`, `lsp_hover`/`lsp_definition`/`lsp_references`/`lsp_rename`, `lsp_code_actions`/`lsp_apply_code_action`, `git_status`/`git_diff`/`git_stage`/`git_commit`, `task_list`/`task_run`/`task_output`, and the `debug_*` tools. LSP tools work on buffers that are open in the session; `diagnostics_get` with an empty path returns problems for every open buffer. `ui_ask` blocks until a human answers and survives client detach; `ezh mcp --agent kimi` names the connection for policies and the action log.

### SpannerCG MCP server

> **Migration note:** SpannerCG now also works as a regular shared MCP server via `[mcp.servers.spannercg]` (see §Shared MCP below). The legacy `[spannercg]` section keeps working unchanged and is merged as the base layer for the server name `spannercg`; to migrate, move the settings into `[mcp.servers.spannercg]` and remove `[spannercg]` — `ezh doctor` prints this notice when both exist. ezh never edits either file for you.

SpannerCG (`github.com/cloudspannerecosystem/spannercg`) exposes `spannercg_explore` and `spannercg_list_repos` over Google Cloud Spanner or local Spanner Omni. It requires **Node.js >= 22.16.0** (it uses `node:sqlite` with FTS5). If the default `node` on `PATH` is older than 22.16.0, prepend a Node 22+ bin directory in `env.PATH` or point `command` at an absolute binary/wrapper that uses Node 22+.

Configure `[spannercg]` in `~/.ezh/config/config.toml` and optionally override it per project in `.ezh.toml`:

```toml
[spannercg]
enabled = true
# default: command = ["spannercg", "serve", "--mcp"]
command = ["spannercg", "serve", "--mcp"]
tools = "explore,node,callers" # optional SPANNERCG_MCP_TOOLS

[spannercg.env]
PATH = "/opt/homebrew/opt/node@22/bin:/usr/bin:/bin"
# SPANNERCG_MCP_TOOLS in env takes precedence over tools when both are set
```

Project `enabled`, `command`, and non-empty `tools` override global values; `env` tables are merged with project keys winning. When `enabled = true`, ezh passes SpannerCG directly to every ACP agent in `session/new` `mcpServers` (`{ "name": "spannercg", "command": ..., "args": [...], "env": [{"name": ..., "value": ...}] }`, with `args`/`env` always arrays) and re-applies the same list when `/clear` starts a new ACP session. The ACP agent starts the SpannerCG process itself; ezh does not start it separately.

For PTY or external MCP agents, print a standard `mcpServers` snippet without needing a running session:

```sh
ezh mcp config --server spannercg
```

Example output with the config above:

```json
{
  "mcpServers": {
    "spannercg": {
      "command": "spannercg",
      "args": [
        "serve",
        "--mcp"
      ],
      "env": {
        "PATH": "/opt/homebrew/opt/node@22/bin:/usr/bin:/bin",
        "SPANNERCG_MCP_TOOLS": "explore,node,callers"
      }
    }
  }
}
```

`--server spannercg` prints the `spannercg` entry even when `enabled` is false or unset. `--server all` prints `ezh` plus `spannercg` only when `enabled = true`; `--server ezh` (the default) is unchanged. With `--client antigravity|agy`, `--server spannercg` and `--server all` also print the standard JSON `mcpServers` block, which Antigravity reads from `.agents/mcp_config.json` (merge it into that file yourself). ezh never edits another agent's configuration file.

#### Local Spanner Omni setup on this dev machine

This repo (`spannercg.json` with `"repoId": "DmitriiTrifonov/ezh"`) is onboarded to a local Spanner Omni container and `.ezh.toml` enables `[spannercg]`. The container runs `start-single-server --listen-addresses 0.0.0.0` published with `-p 15000:15000` (instead of `--network host`, so Docker Desktop host networking does not need to be enabled) on named volume `spannercg-omni` with `--restart unless-stopped`. If MCP or CLI calls fail with `ECONNREFUSED` on `localhost:15000`, run `docker start spannercg-omni` and wait for `Spanner is ready` in `docker logs spannercg-omni`. Machine connection coordinates live in `~/.config/spannercg/config.json` (`backend: "omni"`); only `repoId` and corpus excludes belong in committed `spannercg.json` (`.spannercg/` holds a local scratch SQLite DB and stays out of git).

On this machine the default `node` is `v22.15.0` (rejected by SpannerCG's version check); nvm Node `v24.21.0` is at `~/.nvm/versions/node/v24.21.0/bin`. `~/.ezh/config/config.toml` points `command` at `~/.nvm/versions/node/v24.21.0/bin/spannercg` (`serve`, `--mcp`) and sets `env.PATH` with that directory first. For CLI runs prepend it yourself:

```sh
export PATH="$HOME/.nvm/versions/node/v24.21.0/bin:$PATH"
spannercg explore "<question>"   # or: spannercg repos, spannercg sync
```

SpannerCG was indexed with `--store-source` and without SCIP (best-effort name references); `spannercg index --scip ...` adds compiler-exact references, and `spannercg sync` updates changed files. Set `[spannercg] tools` (or `SPANNERCG_MCP_TOOLS` inside `env`) to expose extra MCP tools such as `explore,node,search,callers`; by default only `spannercg_explore` is advertised.

Implementation wiring: `config.ResolveSpannerCG` merges global and project `[spannercg]` (project `enabled`/`command`/`tools` win, `env` maps merge); `server.agentMCPServers` (in `internal/server/mcp.go`, via `config.ResolveMCP`) returns the resolved shared server set — including the `spannercg` entry built from the legacy layer — with `env` sorted by name, stored immutably on `acpAgent.mcpServers` (`a.mcpServers`) and passed to `NewSessionDetailed` for both the initial `session/new` and `/clear` (`clearSession`). See `docs/ARCHITECTURE.md` for the Russian design summary.

## Shared MCP

The `[mcp]` section (task 24) declares one shared set of MCP servers for every agent, in both `~/.ezh/config/config.toml` and the project `.ezh.toml`:

```toml
[mcp]
default_profile = "coding"   # optional session-level default

[mcp.profile.coding]
tags = ["db", "code-search"]  # profile tag "*" matches every server

[mcp.servers.github]
enabled = true               # *bool, default false at every layer
command = ["npx", "-y", "@mcp/server-github"]
tags = ["code-search"]
# allow_offline = true       # may be passed with EZH_MCP_OFFLINE=1

[mcp.servers.github.env]
GITHUB_TOKEN = "$GITHUB_TOKEN"   # env reference, never a literal secret
```

- **Merge:** per server name, `legacy [spannercg]` (only for `spannercg`) → global `[mcp]` → project `[mcp]`; `enabled`/`command` win top-down, `env` maps merge with higher layers winning, `tags` replace when non-empty.
- **Profiles/tags:** with a profile selected, a server is included only when its tags intersect the profile's tags; untagged servers are excluded (anti-bloat for local models). Selection precedence: `--mcp-profile` flag → `EZH_MCP_PROFILE` env → project `default_profile` → global `default_profile`.
- **ACP:** every enabled, filtered server is passed to ACP agents in `session/new` `mcpServers` (sorted by name, `args`/`env` always arrays, no `type` field) and re-applied from the immutable snapshot on `/clear`. `{workspace}` in args/env expands to the agent's own directory (its worktree dir with `--worktree`).
- **Offline guard:** `EZH_MCP_OFFLINE=1` excludes servers without an authoritative `allow_offline = true` and logs the exclusion to the agent transcript. This is declarative filtering only; a committed `.ezh.toml` can never relax it, and real per-request enforcement lands with the optional Stage 2 proxy.
- **Secrets:** `$VAR`/`${VAR}` references are expanded in memory only for the ACP wire. `ezh mcp config` snippets keep raw references (no expanded secrets), the agent journal records server names only, and `.ezh.toml` rejects literal secret-shaped env values (`token|secret|password|api[_-]?key|passwd`).

For PTY or external MCP agents, `ezh mcp config` renders the same resolved set without a session: `--server ezh|spannercg|all|<name>` (any declared server, even disabled) and `--profile <name>` to preview what one profile would deliver. Unknown names exit with code 2. `ezh doctor` runs the `[mcp]` resolve check and prints a deprecation notice when legacy `[spannercg]` and `[mcp.servers.spannercg]` coexist.

## Running agents in tiled panels

Start and manage an agent from inside ezh:

```
:agent                 # run agents.default
:agent kimi            # shorthand for :agent run -- kimi
:agent antigravity     # shorthand for :agent run -- agy
:agent agy             # same, using the binary name
:agent list
:agent show kimi-1
:agent close kimi-1
:agent tile left|right|top|bottom
:agent resize <cells>
:agent full            # expand the focused panel to the whole screen
:agent hide
:agent focus
```

`ezh agent antigravity`/`ezh agent agy` and `ezh agent acp antigravity`/`ezh agent acp agy` do the same from a shell. Install Antigravity CLI (`agy`) and sign in once with `agy` or `agy acp --login`; `agy acp` reuses those cached credentials.

`ezh agent run -- kimi` from another terminal in the same project starts the same kind of server-owned panel. Multiple visible panels share the selected side of the editor, so code and agents remain on screen together.

You can set a default command with arguments in `~/.ezh/config/config.toml`:

```toml
[agents]
default = ["kimi", "--continue"]
```

Then `ezh agent run` and `:agent run` use that command. There is no built-in default, and an explicit command after `--` overrides the setting. The CLI must be installed and available in `PATH`.

## ACP chat

`:agent acp kimi` (or the explicit `:agent acp -- kimi acp`) starts an ACP agent in a chat window instead of a PTY. `:agent acp antigravity` (or `:agent acp agy`) is the same for Antigravity CLI (`agy acp`), and `:agent acp opencode` for OpenCode (`opencode acp`). `Enter` sends a prompt, `Shift-Enter` or `Alt-Enter` inserts a newline, arrow keys (`Left`/`Right`/`Up`/`Down`), `Home`/`End`, `Delete`/`Backspace`, and mouse clicks move and edit at the cursor inside the input (`Up`/`Down` scroll the transcript when at the top/bottom input row), and `Esc` hides the window while the agent keeps running; `:agent show <id>` reopens it. Press `Ctrl-g` (or click `Ctrl-g vim` in the chat status bar) to toggle full Vim editing mode in the input box (`VIM NORMAL`/`VIM INSERT`/`VIM VISUAL`, with motions, operators, text objects, visual selection, and undo/redo); press `Esc` from Vim Normal (or `Ctrl-g`) to exit Vim mode without collapsing the chat. Dragging over the transcript selects text, and `Ctrl-c` or right-click copies it to both the system clipboard and the chat's internal clipboard. `Ctrl-v` inserts the copied text into the input. On macOS, `Cmd-c`/`Cmd-v` copy and paste the system clipboard; on Linux use `Ctrl-Shift-c`/`Ctrl-Shift-v`. Terminal bracketed paste also inserts directly. Without a selection, `Ctrl-c` cancels the running turn and drops the queued follow-ups. While the agent is busy, `Enter` appends the message to a per-agent follow-up queue (`you (queued): …` in the transcript, `working · queued: N` in the chat status) and it is sent automatically as the next prompt, in FIFO order, when the turn returns; `/followup <msg>` queues explicitly, `/queue clear` drops the queue without touching the active turn, and `/steer <msg>` sends `session/cancel`, waits briefly (up to 5s) for the turn to stop and sends the message ahead of queued follow-ups (if the agent ignores the cancel, the message goes out when the turn ends instead of racing a second prompt). Agent exit and session close clear the queue. Responses preserve newlines and render full Markdown (headings, bullet/numbered/check lists with hanging indents, blockquotes, horizontal rules, syntax-highlighted fenced code blocks, GFM tables with alignment and cell wrapping, bold, italic, inline code, and clickable links — Markdown `[label](target)`, reference `[label][ref]`, autolinks `<url>`, and bare `http(s)://`/`file://` URLs): clicking a repository file link opens it in the editor (supporting `#L42`, `:42:5`, and `#heading`), clicking a directory opens it in the Project tile, and clicking an external URL opens it on the attached client without interfering with drag selection; slash-command responses start after a blank line. `/clear` issues a new ACP `session/new` in the same process and chat tile, then clears the visible transcript and resets per-session usage stats; the command itself is not sent as a prompt. `/compact` and `/compress` (with optional arguments) are forwarded to the agent with a `compacting` status, automatically translating between `/compact` and `/compress` when the agent advertises only one of them via `available_commands_update`. `/usage` is handled locally on the server without blocking on the running turn or compaction—so it works even while the agent is busy or compacting (including from Vim mode)—reporting live task state, active model and reasoning effort when advertised, context window and cost from `usage_update`, token totals from `session/prompt` results, turn/compaction counts, advertised slash commands, and for Antigravity (`agy acp`) the live account quota from `agy usage --json` (5s timeout, with a graceful fallback if unavailable). `/model [name]` and `/effort [level]` switch the live ACP session's model and reasoning effort via `session/set_config_option` (falling back to `session/set_model` when an agent exposes only `models`, and syncing live changes from `config_option_update`): a unique argument switches immediately, while no argument (or an ambiguous filter) opens the interactive selector. Permission requests appear in the same approvals window as MCP policies (`y` allows, `n` rejects). When an ACP agent asks interactive questions via `elicitation/create` (form mode) or a multi-choice `session/request_permission`, ezh opens the interactive question selector (`Agent asks`, never auto-approved even in `auto` mode) supporting single-select, multi-select (`Space`/`1..9`), multi-question forms (`Tab`/`Shift-Tab`), text/number inputs, and mouse clicks (`Enter` confirms, `Esc` cancels, `Ctrl-q d` detaches), and logs the question and answer to the chat transcript. Switching an agent to `auto` with `:agent permissions <id> auto` or `a` in its approval window also accepts all diffs it accumulated before the switch and closes their review. In a diff review screen for a PTY, ACP or Pi RPC agent, `a` or `[Auto session]` accepts pending diffs and disables diff review for the rest of the session; for ACP this keeps the current `ask`/`semi` tool permission mode unchanged (re-running `:agent permissions ask|semi` restores diff review). PTY agents support session-local `ask`/`auto` diff review too: `:agent permissions auto` targets the focused PTY, accepts its pending diffs and leaves subsequent filesystem edits without review. PTY auto does not answer prompts inside the terminal application and resets when the process exits or the session stops. `EZH_AGY_REAL=1 go test ./internal/acp -run TestRealAntigravity` checks a signed-in Antigravity CLI.

## Policies and edit review

MCP edits use the `propose` mode by default: `:agent review kimi` opens the accumulated changes, `y`/`n` accept or revert a hunk, `]h`/`[h` move between hunks, `Y`/`N` handle the whole file and `Ctrl-s` saves. Set `mode = "direct"` in the policy to apply edits immediately.

```toml
[agents]
mode = "propose"
allow = ["buffer.read", "lsp.*", "diagnostics.*", "search.*", "git.status", "git.diff"]
ask   = ["buffer.edit", "task.run", "git.stage"]
deny  = ["git.push", "git.commit"]

[agents.policies.kimi]
mode = "direct"
deny = ["git.push"]
```

The same table can live in a project's `.ezh.toml`; project values win. `ask` requests wait in a queue when no client is attached, and the status bar shows `⚙ 2 agents · 1 waiting`.

## Isolated worktrees

Give an agent an isolated worktree and leave the branch for review:

```sh
ezh agent run --worktree feature-x -- kimi
ezh agent acp --worktree feature-y -- kimi acp
:agent run --worktree feature-z -- opencode
```

The worktree is created under `$EZH_HOME/state/worktrees/<session>/`; the original checkout stays on its branch. Review the result with ordinary git commands (`git diff main...feature-x`) or a second ezh session.

## Project tasks

Project tasks come from `.ezh.toml` and run in the server:

```toml
[tasks.test]
command = ["go", "test", "./..."]

[tasks.lint]
command = ["go", "vet", "./..."]
dir = "internal"
```

`:task run test`, `:task list` and `:task output` control them from the editor; agents use the `task_run`/`task_output` MCP tools.

## Panel navigation and logs

Right-click the `✦` agent icon or the `⚙ N agents` status indicator to switch between PTY and ACP agents or group them by dock side. Grouped agents share one tile with a tab strip: click a tab to activate it. Right-click an agent tab or its status bar to attach it to the group or detach it into a separate tile. PTY and ACP tabs can share a group; inactive agents keep running, hidden PTYs keep their last size, and each ACP chat retains its transcript, draft input and scroll position. Opening a second ACP agent automatically groups the visible chats instead of replacing the previous one.

`F10` returns keyboard focus to the editor without hiding agent panels; from a full-screen panel it restores the tiled layout. `:agent full` (or `Ctrl-q f` in a panel) expands the focused panel to the whole screen, and repeating the command tiles it back. The wheel and `Shift-PgUp`/`Shift-PgDn` scroll the panel history; when the agent app enables mouse reporting, wheel events are forwarded to it so full-screen TUIs scroll their own transcript. `:set mouse=off` releases mouse capture so the surrounding terminal can select text natively; `:set mouse=on` takes the pointer back. `Space i` focuses or cycles visible panels, or opens the agent list when none are visible. In a focused panel, `Ctrl-q i` cycles panels, `Ctrl-q a` hides the panel without stopping its process, and `Ctrl-q d` detaches the TUI. When an agent exits, focus returns to the editor but its final screen remains visible; `ezh agent show <id>` can reopen it from a shell. `:agent log <id>` opens the structured action log written to `$EZH_HOME/state/agents/`.

## Developer notes

- PTY presets only expand an explicit name: `kimi` → `kimi` (ACP `kimi acp`), `antigravity`/`agy` → `agy` (ACP `agy acp`), `opencode` → `opencode` (ACP `opencode acp`), `pi` → `pi` (RPC `pi --mode rpc`). A known-CLI preset is never a default; `agents.default` is only used when the user sets it, and an explicit command after `--` overrides it. The optional authenticated Claude WebSocket bridge in `internal/agent` is disabled by default.
- PTY agent internals: `internal/term` owns PTYs and immutable VT frames; `internal/agent` owns server-side agents, review IPC and the optional Claude bridge. Agent panels forward clicks/drag/release and wheel to the app when it enables mouse reporting (`:set mouse=off` releases capture for native text selection). A `×` button in the panel's status bar or `Ctrl-q x` stops the focused agent (`:agent close`), while `Ctrl`+right-click hides a panel without stopping it; hidden running panels show as clickable chips in the editor status line, which reopen them. When an agent exits, its panel closes and focus returns to the editor, and an `ezh agent run` client detaches back to its shell; `ezh agent show` can reopen its final screen. `y`/`n` answer a Claude diff.
- Policies and edits: policies live in `config.Agents`/`config.ProjectAgents` and gate MCP/ACP connections through the per-connection `rpc.Middleware`; `propose` edits are tracked in `core.changeset` and reviewed with `:agent review`, while `direct` applies immediately.
- ACP internals: `internal/acp` is a JSON-RPC-over-stdio client; `internal/server/acp.go` owns ACP sessions and their chat transcript, and `core.chat` renders it in a tile. `agent.Info.Kind` is `pty`, `acp` or `rpc`. PTY auto diff review cannot answer prompts inside the terminal application and resets when the process exits or the session stops.
- Pi RPC internals: `internal/pirpc` is the Pi JSONL RPC client (strict LF framing, orderly stdin-EOF shutdown) and `internal/server/pirpc.go` drives Pi conversations inside the shared `panelChat` tile (`agent.Info.Kind = "rpc"`). `EZH_PI_REAL=1 go test ./internal/pirpc ./internal/server -run TestRealPi` checks a local `pi` binary. Questions (`ui.ask`), tasks (`internal/task`), desktop notifications and the JSONL action journal are server-owned and must stay off the core goroutine.
- Integration tests use real Unix and WebSocket connections and set both `EZH_HOME` and `CLAUDE_CONFIG_DIR` to temp dirs; `EZH_AGY_REAL=1 go test ./internal/acp -run TestRealAntigravity` checks a signed-in Antigravity CLI.
