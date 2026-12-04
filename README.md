# ezh

A terminal IDE that combines vim keys with IntelliJ IDEA tooling and is built for AI agents.

> Early stage: the multi-file IDE shell, detachable server sessions, tree-sitter highlighting, MCP and tiled agent terminals are implemented. LSP and git integration are still ahead.

- **vim + select.** Modal editing on one selection-based core, with mouse support and external-file reloads for every open buffer.
- **Project navigation.** Open files in tabs or vertical splits, browse the project tree, and use Search Everywhere, Find Action and right-click menus.
- **Tree-sitter highlighting.** Dynamically loaded grammars support multiline constructs; a cached regex highlighter remains the fallback when a grammar is unavailable or CGO is disabled.
- **Detach and keep working.** The session runs as a server and the TUI is only a client. Agents and unsaved buffers survive detach.
- **Any agent CLI.** `:agent run -- <command>` in the editor (or `ezh agent run -- <command>` from a shell) starts exactly the command supplied by the user. An optional default can be configured; an explicit command always overrides it. Kimi Code, OpenCode, Pi, Claude and other CLIs run in server-owned PTY panels.
- **Editor access for agents.** `ezh mcp` exposes versioned buffer reads, edits and saves to MCP-compatible agents over stdio. An optional Claude IDE WebSocket bridge provides selections and blocking diff review: `y` accepts and saves, `n` rejects.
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
```

`Space e` toggles the project tree, `Space Space` opens Search Everywhere, and `Space a` opens Find Action. `Ctrl-w h/l/w/c` switches or closes editor splits. Tabs, the tree, palettes and split borders also work with the mouse; right-click opens a context menu.

## Tree-sitter grammars

Install a grammar with `git` and a C compiler available in `PATH`:

```sh
bin/ezh grammar fetch go
```

Supported names are `go`, `rust`, `python`, `javascript`, `typescript`, `tsx`, `json`, `c`, `cpp` and `lua`. Sources go to `$EZH_HOME/cache/grammars`, temporary compiler files to `$EZH_HOME/cache/tmp`, and the dynamic library and highlight query to `$EZH_HOME/grammars`. Nothing is installed globally.

## Agents and MCP

To let Kimi Code access the editor, print the MCP configuration for the running session:

```sh
bin/ezh mcp config --session myproj
```

Merge the printed `mcpServers` entry into `~/.kimi-code/mcp.json` (or `$KIMI_CODE_HOME/mcp.json`). ezh never modifies Kimi's configuration. Start a new Kimi session after changing this file.

Start and manage an agent from inside ezh:

```
:agent                 # run agents.default
:agent kimi            # shorthand for :agent run -- kimi
:agent list
:agent show kimi-1
:agent close kimi-1
:agent tile left|right|top|bottom
:agent resize <cells>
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

`F10` returns keyboard focus to the editor without hiding agent panels. `Space i` focuses or cycles visible panels, or opens the agent list when none are visible. In a focused panel, `Ctrl-q i` cycles panels, `Ctrl-q a` hides the panel without stopping its process, and `Ctrl-q d` detaches the TUI. When an agent exits, focus returns to the editor but its final screen remains visible; `ezh agent show <id>` can reopen it from a shell.

## License

Apache-2.0
