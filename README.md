<p align="center">
  <img src="docs/logo.png" alt="ezh logo" width="180" />
</p>

<h1 align="center">ezh</h1>

<p align="center">
  A terminal IDE that combines vim keys with IntelliJ IDEA tooling and is built for AI agents.
</p>

![ezh terminal IDE with tiled AI agents](docs/screenshot.png)

> Early stage: the multi-file IDE shell, detachable server sessions, remote sessions over SSH, tree-sitter highlighting, language servers, a DAP debugger, git integration, MCP, ACP, tiled agent terminals and git-installed plugins are implemented.

- **vim + select.** Modal editing on one selection-based core, with mouse support and external-file reloads for every open buffer.
- **Project navigation.** Open files in tabs or vertical splits, browse the project tree, and use Search Everywhere, Find Action and right-click menus.
- **Tree-sitter highlighting.** Dynamically loaded grammars support multiline constructs; a cached regex highlighter remains the fallback when a grammar is unavailable or CGO is disabled.
- **Language servers.** Lazy LSP processes per language and workspace root provide diagnostics, completion, hover, definition, references, rename, code actions and formatting. Servers are configured in `[languages]`; `ezh lsp install` keeps them under `$EZH_HOME`.
- **Debugging.** Breakpoints in the gutter, `F5`/`F9`/`F10`/`F11` stepping and a Debug panel with the call stack and variables. Go runs through `dlv dap`; any other Debug Adapter Protocol adapter is configured in `[debuggers]`. The same `debug.*` operations are available through the Core API and MCP.
- **Git in the editor.** Gutter signs, `]c`/`[c` hunk navigation, stage/revert by hunk, inline blame, a commit window, log with commit patches, branches, stash, worktrees and a 3-way merge view for conflicts (ours | result | theirs). `ezh mergetool` plugs that view into `git mergetool`. The same status/diff/stage/commit operations are exposed through the Core API and MCP.
- **Detach and keep working.** The session runs as a server and the TUI is only a client. Agents and unsaved buffers survive detach.
- **Remote sessions.** `ezh ssh host /path/to/project` starts the session on that host and attaches the local TUI over SSH. Detach closes only the SSH connection; the remote session, its agents and unsaved buffers keep running.
- **Any agent CLI.** `:agent run -- <command>` in the editor (or `ezh agent run -- <command>` from a shell) starts exactly the command supplied by the user. An optional default can be configured; an explicit command always overrides it. Kimi Code, OpenCode, Pi, Claude and other CLIs run in server-owned PTY panels.
- **ACP chat.** `:agent acp -- kimi acp` (or `ezh agent acp -- kimi acp`) drives an Agent Client Protocol agent in a chat window: streamed answers, reasoning, tool calls, plans, cancellation and permission requests. The agent keeps running after detach.
- **Editor access for agents.** `ezh mcp` exposes versioned buffer reads, edits and saves, diagnostics and LSP queries to MCP-compatible agents over stdio. An optional Claude IDE WebSocket bridge provides selections and blocking diff review: `y` accepts and saves, `n` rejects.
- **Policies, review and worktrees.** `config.toml`/`.ezh.toml` allow, ask or deny Core API methods per agent; `ask` requests wait in a queue across detach. MCP edits in `propose` mode collect into `:agent review` changesets with per-hunk accept/revert. `--worktree feature-x` gives an agent an isolated git worktree and leaves the branch for review. `:task run <name>` runs project tasks from `.ezh.toml` and streams their status to agents.
- **Plugins from git.** `ezh plugin add github.com/user/repo@v1.2.0` clones into `$EZH_HOME/plugins`, asks before granting capabilities and pins the exact commit in `plugins.lock`. Lua plugins add commands, keys, scratch panels, event handlers and buffer edits through `ezh.*`; process plugins connect to the same Core API as agents. `update`, `rm` and `sync` keep the installation reproducible.
- **Small and tidy.** One Go binary for macOS and Linux. State lives in `~/.ezh` (or `$EZH_HOME`). Claude's temporary IDE discovery lock is created only when its bridge is explicitly enabled.

See [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md) (in Russian) for the design and roadmap.

## Build and run

Requires Go 1.27+. The default tree-sitter build also needs a C compiler.

```sh
make build          # bin/ezh
make check          # go vet + CGO and pure-Go test matrices
bin/ezh path/to/file
```

For a pure-Go build with regex highlighting only:

```sh
CGO_ENABLED=0 go build -tags notreesitter -o bin/ezh ./cmd/ezh
```

## IDE shell

The command line accepts one initial file; open more inside the session:

```
:tabnew [file]       :tabnext       :tabprev       :tabclose
:vsplit [file]       :only          :wincmd h|l|w|c
:project             :search        :actions
:set number          :set nonumber
:help [topic]        # full manual; F1 / Space ? open a quick reference
```

`gt` and `gT` switch to the next and previous tab from Normal mode.

`Space e` toggles the project tree, `Space Space` opens Search Everywhere, and `Space a` opens Find Action. `Ctrl-w h/l/w/c` switches or closes editor splits. Tabs, the tree, palettes and split borders also work with the mouse; right-click opens a context menu. `F1` or `Space ?` opens a filterable quick reference, and `:help [topic]` opens the full manual in a scratch tab (`:q` closes it).

## Remote sessions

The editor runs on the remote host; only the TUI and the SSH connection are local:

```sh
ezh ssh devbox /srv/project      # start the session there if needed
ezh ssh --session project devbox # reattach to an existing one
ezh ssh --no-start --session project devbox
```

`ezh` must be installed in `PATH` on the remote host. The path is remote: use an absolute path or a relative one (`.` is the remote login directory); paths with spaces work because arguments are quoted, but `~` is not expanded. The session is an ordinary detached server, so `Ctrl-q d` / `:detach` only closes SSH — agents, LSP servers and unsaved buffers keep working on the remote machine, and `ezh ssh` brings them back. Use `ezh start [path]` on a machine to create a headless session without attaching at all.

Ports and keys go in `~/.ezh/config/config.toml`:

```toml
[remote]
ssh = "ssh"
args = ["-p", "2222", "-i", "~/.ssh/work"]
ezh = "ezh"          # remote executable, or an absolute path
```

If non-interactive SSH does not see `ezh` in `PATH`, set `remote.ezh` to its absolute path on the remote host. `--ssh-arg` adds one more argument for a single invocation. `ezh bridge` is the remote-side relay used by `ezh ssh`; it is normally started by SSH, not by hand.

## Language servers

LSP starts lazily when a buffer of a known language opens; nothing runs until then. Built-in defaults cover Go, Rust, Python, JavaScript/TypeScript/TSX, JSON, C/C++ and Lua. Override a command or add a language in `~/.ezh/config/config.toml`:

```toml
[languages.go]
command = ["gopls"]

[languages.zig]
extensions = [".zig"]
root_markers = ["build.zig"]
command = ["zls"]
language_id = "zig"
```

Install a server under `$EZH_HOME/lsp` (nothing is installed globally):

```sh
bin/ezh lsp install gopls
bin/ezh lsp install rust-analyzer
bin/ezh lsp status
```

Supported install names include `gopls`, `rust-analyzer`, `pyright`, `typescript-language-server` and `vscode-json-language-server`; each installs into `$EZH_HOME/lsp/bin` (npm packages are symlinked there). `clangd` and `lua-language-server` are used from `PATH` or configured with an explicit command.

In the editor: `Ctrl-Space` completes in insert mode (`Tab` accepts), `K` shows hover, `Space d` goes to definition, `Space r` lists references, `Space n` renames, `Space c` (or `Alt-Enter`) opens code actions, `Space f` formats, and `Space p` lists problems. Each is also a `:` command (`:hover`, `:definition`, `:references`, `:rename <new>`, `:codeaction`, `:format`, `:problems`).

## Git

When the session's project belongs to a git worktree, the editor shows `+ ~ -` signs in the gutter, the branch and changed-file count in the status line, and inline blame at the end of the current line.

```
]c / [c              next / previous hunk
Space g s / r        stage / revert the hunk under the cursor
Space g f / u        stage / unstage the whole file
Space g d / c / l    diff / commit window / log
Space g b / t        inline blame / status
Space g m            merge view for conflict markers
:git branch [name]   list branches, or create and switch
:git checkout <b>    switch branch
:git stash [pop]     stash or restore changes
:git commit -m "…"   open the commit window with a prefilled message
:git merge           open the merge view for the active file
:git worktree add <path> [branch]
```

In the commit window `Space` toggles a file, `a` toggles all, `Tab` moves to the message, `Ctrl-s` commits and `Ctrl-a` toggles amend. In the log, `j`/`k` select a commit and `Enter` opens its patch; `Esc` returns. A conflicting file opens the merge view from the git status palette with `Enter`; there `o` takes ours, `t` theirs, `b` both, `u` undoes a choice, `n`/`p` move between conflicts, and `Ctrl-s` applies the result, saves the file and stages it. Closing the view without `Ctrl-s` leaves the buffer untouched. Git commands run asynchronously in the session: the editor never waits for the CLI, and the branch update still appears after an agent stages or commits through the API.

`git.status`, `git.diff`, `git.stage` and `git.commit` are available to agents through the Core API; `ezh mcp` exposes them as `git_status`, `git_diff`, `git_stage` and `git_commit`.

### git mergetool

`ezh mergetool` opens the same 3-way view from `git mergetool`. It accepts either one merged file or git's `$LOCAL $BASE $REMOTE $MERGED` order. The editor runs in the project session, so the session (with its buffers and agents) survives after the tool exits. Once the saved file has no conflict markers left, the TUI closes by itself, the file is staged and the command exits with code 0; detaching with conflicts still present exits with 1.

```sh
git config --global merge.tool ezh
git config --global mergetool.ezh.cmd 'ezh mergetool "$LOCAL" "$BASE" "$REMOTE" "$MERGED"'
git config --global mergetool.ezh.trustExitCode true
```

## Debugging

Go debugging works out of the box when `dlv` is on `PATH`. Set a breakpoint with `F9` or `:break`, press `F5` to start, and use the Debug panel (`Space b`) to inspect frames and variables.

```
F5 / Shift-F5          start or continue / stop
F9                     toggle a breakpoint on the cursor line
F10 / F11 / Shift-F11  step over / into / out
Space b                show, focus or hide the Debug panel
:debug start [program] start with another program (default: the active file's directory)
:debug over|into|out   step from the command line
:debug continue|pause|stop
:debug breakpoints     list breakpoints
:debug output          open the program output in a scratch tab
:debug eval <expr>     evaluate an expression in the current frame
:break [list|clear|add|delete] [line]
```

The panel lists frames first and the scopes of the selected frame below. `j`/`k` move, `Enter` selects a frame or expands a value, `h` collapses it, and `q` hides the panel. Breakpoints are red dots in the gutter; the paused line is marked with `▶`.

Configure another adapter in `~/.ezh/config/config.toml`:

```toml
[debuggers.go]
command = ["dlv", "dap"]
transport = "tcp"          # stdio or tcp
request = "launch"         # launch or attach
launch = { mode = "debug", program = "${fileDir}" }

[debuggers.python]
extensions = [".py"]
command = ["python3", "-m", "debugpy.adapter"]
transport = "stdio"
launch = { program = "${file}" }
```

`${file}`, `${fileDir}` and `${workspace}` are expanded in launch and attach arguments. `debug.status`, `debug.breakpoints`, `debug.start/stop/continue/step`, `debug.stack/variables/evaluate` are exposed through the Core API and the `debug_*` MCP tools; `debug.changed` reports pauses and restarts. `EZH_DAP_REAL=1 go test ./internal/dap -run TestRealDelve` checks a real `dlv dap` when it is installed.

## Tree-sitter grammars

Install a grammar with `git` and a C compiler available in `PATH`:

```sh
bin/ezh grammar fetch go
```

Supported names are `go`, `rust`, `python`, `javascript`, `typescript`, `tsx`, `json`, `c`, `cpp` and `lua`. Sources go to `$EZH_HOME/cache/grammars`, temporary compiler files to `$EZH_HOME/cache/tmp`, and the dynamic library and highlight query to `$EZH_HOME/grammars`. Nothing is installed globally.

## Plugins

Install a plugin from git into `$EZH_HOME/plugins`; its exact commit goes into `$EZH_HOME/config/plugins.lock`:

```sh
bin/ezh plugin add github.com/user/ezh-harpoon@v1.2.0
bin/ezh plugin add --yes ./local-plugin
bin/ezh plugin list
bin/ezh plugin update [name]   # prints git log and diff --stat first
bin/ezh plugin rm name         # also removes data/<name>
bin/ezh plugin sync            # match [plugins] install in config.toml
```

Without a ref the latest tag is used and `update` follows tags; with a ref the plugin stays on that tag or commit. Before installing, ezh prints the requested capabilities and asks; `--yes` skips the prompt. New capabilities on update are confirmed again, while dropping permissions needs no prompt.

A plugin is a folder with `plugin.toml` and an entry script:

```toml
name = "harpoon"
version = "0.3.0"
api = "1"
kind = "lua"
entry = "init.lua"
capabilities = ["command", "keymap", "buffer.read", "ui.notify", "data"]
```

```lua
ezh.command("harpoon-mark", function()
  local b = ezh.buffer()
  ezh.write_data("marks", b.path)
  ezh.notify("marked " .. b.name)
end)

ezh.map("n", "<F2>", "harpoon-mark")
ezh.on("buffer.saved", function(ev) ezh.notify("saved " .. ev.path) end)
```

Commands appear in Find Action and `:plugins`; `ezh.map` binds one key in normal, insert, visual or visual-line mode. The Lua API also has `ezh.buffers`, `ezh.edit`, `ezh.save`, `ezh.open`, `ezh.reveal`, `ezh.panel` for scratch panels, `ezh.task` and `ezh.read_data`/`ezh.write_data`. Every Lua call is checked against the manifest's capabilities, and Lua plugins can only write under `$EZH_HOME/data/<name>/`.

Set `kind = "process"` with an executable entry for a plugin in any language. ezh starts it with `EZH_SESSION`, `EZH_SOCKET`, `EZH_PLUGIN` and `EZH_PLUGIN_DATA`, and the process talks JSON-RPC to the same Core API as agents and the TUI; its output goes to `$EZH_HOME/state/plugins/<name>.log`. A process plugin is a trusted client, not a sandbox: its capabilities are declarative, so install process plugins only from sources you trust.

Keep the list declarative and let sync enforce it:

```toml
[plugins]
install = ["github.com/user/ezh-harpoon@v1.2.0", "gitlab.com/x/y"]
```

## Agents and MCP

To let Kimi Code access the editor, print the MCP configuration for the running session:

```sh
bin/ezh mcp config --session myproj
```

Merge the printed `mcpServers` entry into `~/.kimi-code/mcp.json` (or `$KIMI_CODE_HOME/mcp.json`). ezh never modifies Kimi's configuration. Start a new Kimi session after changing this file.

The bridge exposes `session_info`, `buffer_list`/`buffer_read`/`buffer_edit`/`buffer_save`, `ui_reveal`/`ui_notify`/`ui_ask`, `diagnostics_get`, `lsp_hover`/`lsp_definition`/`lsp_references`/`lsp_rename`, `lsp_code_actions`/`lsp_apply_code_action`, `git_status`/`git_diff`/`git_stage`/`git_commit`, `task_list`/`task_run`/`task_output`, and the `debug_*` tools. LSP tools work on buffers that are open in the session; `diagnostics_get` with an empty path returns problems for every open buffer. `ui_ask` blocks until a human answers and survives client detach; `ezh mcp --agent kimi` names the connection for policies and the action log.

Start and manage an agent from inside ezh:

```
:agent                 # run agents.default
:agent kimi            # shorthand for :agent run -- kimi
:agent list
:agent show kimi-1
:agent close kimi-1
:agent tile left|right|top|bottom
:agent resize <cells>
:agent full            # expand the focused panel to the whole screen
:agent hide
:agent focus
```

`ezh agent run -- kimi` from another terminal in the same project starts the same kind of server-owned panel. Multiple visible panels share the selected side of the editor, so code and agents remain on screen together.

You can set a default command with arguments in `~/.ezh/config/config.toml`:

```toml
[agents]
default = ["kimi", "--continue"]
```

Then `ezh agent run` and `:agent run` use that command. There is no built-in default, and an explicit command after `--` overrides the setting. The CLI must be installed and available in `PATH`.

`:agent acp -- kimi acp` starts an ACP agent in a chat window instead of a PTY. `Enter` sends a prompt, `Ctrl-c` cancels the turn, `Esc` hides the window while the agent keeps running, and `:agent show <id>` reopens it. Permission requests appear in the same approvals window as MCP policies (`y` allows, `n` rejects).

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

Give an agent an isolated worktree and leave the branch for review:

```
ezh agent run --worktree feature-x -- kimi
ezh agent acp --worktree feature-y -- kimi acp
:agent run --worktree feature-z -- opencode
```

The worktree is created under `$EZH_HOME/state/worktrees/<session>/`; the original checkout stays on its branch. Review the result with ordinary git commands (`git diff main...feature-x`) or a second ezh session.

Project tasks come from `.ezh.toml` and run in the server:

```toml
[tasks.test]
command = ["go", "test", "./..."]

[tasks.lint]
command = ["go", "vet", "./..."]
dir = "internal"
```

`:task run test`, `:task list` and `:task output` control them from the editor; agents use the `task_run`/`task_output` MCP tools.

`F10` returns keyboard focus to the editor without hiding agent panels; from a full-screen panel it restores the tiled layout. `:agent full` (or `Ctrl-q f` in a panel) expands the focused panel to the whole screen, and repeating the command tiles it back. The wheel and `Shift-PgUp`/`Shift-PgDn` scroll the panel history; when the agent app enables mouse reporting, wheel events are forwarded to it so full-screen TUIs scroll their own transcript. `Space i` focuses or cycles visible panels, or opens the agent list when none are visible. In a focused panel, `Ctrl-q i` cycles panels, `Ctrl-q a` hides the panel without stopping its process, and `Ctrl-q d` detaches the TUI. When an agent exits, focus returns to the editor but its final screen remains visible; `ezh agent show <id>` can reopen it from a shell. `:agent log <id>` opens the structured action log written to `$EZH_HOME/state/agents/`.

## License

Apache-2.0
