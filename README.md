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
- **Project navigation.** Tabs, vertical splits, project tree, Search Everywhere, Find Action and right-click menus.
- **Tree-sitter highlighting.** Dynamically loaded grammars for multiline constructs, with a cached regex fallback when CGO is disabled or a grammar is missing.
- **Language servers.** Lazy LSP processes per language and workspace root with diagnostics, completion, hover, navigation, rename, code actions and formatting.
- **Debugging.** Breakpoints in the gutter, `F5`/`F9`/`F10`/`F11` stepping and a Debug panel via DAP (`dlv dap` for Go out of the box, configurable for other languages).
- **Git in the editor.** Gutter signs, hunk stage/revert, inline blame, commit window, log, branches, stash, worktrees and a 3-way merge view (`ezh mergetool`).
- **Detach and keep working.** The session runs as a server and the TUI is only a client — agents and unsaved buffers survive detach.
- **Remote sessions.** `ezh ssh host /path/to/project` runs the session on the remote machine while keeping only the TUI and SSH connection local.
- **Any agent CLI & ACP chat.** Run Kimi Code, Antigravity (`agy`), OpenCode, Pi, Claude or any other CLI in tiled server-owned PTY panels, or drive ACP agents in a chat window.
- **Editor access for agents.** `ezh mcp` exposes buffers, LSP, diagnostics, git, tasks and debugging over stdio, with per-agent policies, diff review (`propose` mode) and isolated git worktrees.
- **Plugins from git.** Capability-checked Lua plugins and Core API process plugins pinned in `plugins.lock`.
- **Small and tidy.** One Go binary for macOS and Linux. State lives in `~/.ezh` (or `$EZH_HOME`).

## Install

### Prebuilt binaries (macOS & Linux)

Install the latest release (with tree-sitter support and SHA-256 checksum verification) into `~/.local/bin`:

```sh
curl -fsSL https://raw.githubusercontent.com/DmitriiTrifonov/ezh/main/install.sh | sh
```

Pin a version or pick another directory:

```sh
curl -fsSL https://raw.githubusercontent.com/DmitriiTrifonov/ezh/main/install.sh | sh -s -- --version v0.1.28 --bin-dir ~/.local/bin
```

Prebuilt `.tar.gz` archives (`darwin`/`linux`, `amd64`/`arm64`) and `checksums.txt` are also attached to every [GitHub Release](https://github.com/DmitriiTrifonov/ezh/releases).

### Via `go install`

Requires Go 1.27+. The default tree-sitter build also needs a C compiler:

```sh
go install github.com/DmitriiTrifonov/ezh/cmd/ezh@latest
```

For a pure-Go install without CGO (regex highlighting only):

```sh
CGO_ENABLED=0 go install -tags notreesitter github.com/DmitriiTrifonov/ezh/cmd/ezh@latest
```

Inside ezh, `:update` installs the latest GitHub release with `install.sh`, and `:update go` runs `go install github.com/DmitriiTrifonov/ezh/cmd/ezh@latest`. Both stream output to the Tests panel and offer to restart after a successful update. Confirming restarts the server and reconnects attached clients; save unsaved files first.

Run it on a file or project directory:

```sh
ezh path/to/file
```

### Build from source

```sh
make build          # bin/ezh
make check          # go vet + CGO and pure-Go test matrices
make size-check     # verify binary <= 15 MiB budget
make package        # build release tarball + checksums.txt in dist/
bin/ezh path/to/file
```

For a pure-Go build from source:

```sh
CGO_ENABLED=0 go build -tags notreesitter -o bin/ezh ./cmd/ezh
```

## Documentation

- [IDE shell & tree-sitter grammars](docs/ide.md) — tabs, splits, project tree, palettes, help and grammar fetching
- [Language servers (LSP)](docs/lsp.md) — built-in servers, configuration, `ezh lsp install` and keybindings
- [Git & mergetool](docs/git.md) — hunks, commit window, log, branches, stash, worktrees and 3-way merge
- [Debugging (DAP)](docs/debugging.md) — breakpoints, stepping, Debug panel and adapter configuration
- [Databases](docs/db.md) — Postgres, MySQL and SQLite through the `:db` tile
- [Remote sessions](docs/remote.md) — running headless sessions over SSH
- [Agents, MCP, ACP & tasks](docs/agents.md) — MCP bridge, tiled PTY agents, ACP chat, policies, review, worktrees and project tasks
- [ACP agents](docs/acp.md) — chat window, slash commands, permission modes and elicitation
- [Pi RPC agents](docs/pi-rpc.md) — `:agent rpc pi`, JSONL protocol, slash commands and extension UI
- [Plugins](docs/plugins.md) — installing from git, Lua API, process plugins and declarative sync
- [Architecture & roadmap](docs/ARCHITECTURE.md) — design decisions and milestones (in Russian)

## License

Apache-2.0
