# ezh

A terminal IDE that combines vim keys with IntelliJ IDEA tooling and is built for AI agents.

> Early stage: the single-file editor, detachable server sessions, MCP and agent terminals are implemented. Multi-file IDE tooling, LSP and git integration are still ahead.

- **vim + select.** Modal editing on one selection-based core, with regex highlighting, mouse support and external-file reloads.
- **Detach and keep working.** The session runs as a server and the TUI is only a client. Agents and unsaved buffers survive detach.
- **Any agent CLI.** `:agent run -- <command>` in the editor (or `ezh agent run -- <command>` from a shell) starts exactly the command supplied by the user. An optional default can be configured; an explicit command always overrides it. Kimi Code, OpenCode, Pi, Claude and other CLIs run in server-owned PTY panels; `:agent list`, `show` and `close` manage them.
- **Editor access for agents.** `ezh mcp` exposes versioned buffer reads, edits and saves to MCP-compatible agents over stdio. An optional Claude IDE WebSocket bridge provides selections and blocking diff review: `y` accepts and saves, `n` rejects.
- **Small and tidy.** One Go binary for macOS and Linux. State lives in `~/.ezh` (or `$EZH_HOME`). Claude's temporary IDE discovery lock is created only when its bridge is explicitly enabled.

See [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md) (in Russian) for the design and roadmap.

## Build and run

```sh
make build          # bin/ezh
make check          # go vet + go test
bin/ezh path/to/file
```

To let Kimi Code access the editor, print the MCP configuration for the running session:

```sh
bin/ezh mcp config --session myproj
```

Merge the printed `mcpServers` entry into `~/.kimi-code/mcp.json` (or `$KIMI_CODE_HOME/mcp.json`). ezh never modifies Kimi's configuration. Start a new Kimi session after changing this file.

Start an agent from inside ezh with the `:agent` command:

```
:agent                 # run agents.default
:agent kimi            # shorthand for :agent run -- kimi
:agent list
:agent show kimi-1
:agent close kimi-1
```

`ezh agent run -- kimi` from another terminal in the same project starts the same kind of server-owned panel.

You can set a default command with arguments in `~/.ezh/config.toml`:

```toml
[agents]
default = ["kimi", "--continue"]
```

Then `ezh agent run` and `:agent run` use that command. There is no built-in default, and an explicit command after `--` overrides the setting.

Use `Ctrl-q a` (or `F10` on terminals or keyboard layouts where Ctrl-q is intercepted) to return to the editor without stopping a running agent, and `Ctrl-q d` to detach the TUI. When the agent exits, the editor comes back automatically and `ezh agent run` returns to the shell; `bin/ezh agent show <id>` reopens the final screen. The CLI must be installed and available in `PATH`.

Requires Go 1.27+.

## License

Apache-2.0
