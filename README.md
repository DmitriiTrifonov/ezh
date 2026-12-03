# ezh

A TUI IDE that combines vim keys with IntelliJ IDEA tooling and is built for AI agents.

> Early stage: architecture is settled, the editor itself is not written yet.

- **vim + IDEA.** Modal editing with two keymaps, `vim` (default) and Helix-like `select`, on one selection-based core. IDE tools sit behind the `Space` leader: project tree, Search Everywhere, Find Action, refactorings.
- **Detach and leave it to agents.** A session runs as a server and the TUI is just a client. Detach, and agents keep working through the Core API (JSON-RPC, MCP bridge, ACP), with versioned edits, review-before-apply and per-agent permissions.
- **LSP, git, mouse.** A full LSP client, hunk-level git, commit/log/merge windows, and full mouse support next to the keyboard.
- **Plugins from git.** `ezh plugin add github.com/user/repo@v1.2`, pinned by SHA. Lua (gopher-lua) and process plugins.
- **Small and tidy.** One Go binary, macOS and Linux. Everything lives in `~/.ezh` (or `$EZH_HOME`), so `rm -rf ~/.ezh` uninstalls it completely.

See [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md) (in Russian).

## Build

```sh
make build   # bin/ezh
make check   # go vet + go test
ezh where    # show every path ezh uses
```

Requires Go 1.27+.

## License

Apache-2.0
