# Language servers (LSP)

LSP starts lazily when a buffer of a known language opens; nothing runs until then. Built-in defaults cover Go, Rust, Python, JavaScript/TypeScript/TSX, JSON, C/C++ and Lua.

## Configuration

Override a command or add a language in `~/.ezh/config/config.toml`:

```toml
[languages.go]
command = ["gopls"]

[languages.zig]
extensions = [".zig"]
root_markers = ["build.zig"]
command = ["zls"]
language_id = "zig"
```

## Installing servers

Install a server under `$EZH_HOME/lsp` (nothing is installed globally):

```sh
bin/ezh lsp install gopls
bin/ezh lsp install rust-analyzer
bin/ezh lsp status
```

Supported install names include `gopls`, `rust-analyzer`, `pyright`, `typescript-language-server` and `vscode-json-language-server`; each installs into `$EZH_HOME/lsp/bin` (npm packages are symlinked there). `clangd` and `lua-language-server` are used from `PATH` or configured with an explicit command.

## Keybindings and commands

In the editor: `Ctrl-Space` completes in insert mode (`Tab` accepts), `K` shows hover, `Space d` goes to definition, `Space r` lists references, `Space n` renames, `Space c` (or `Alt-Enter`) opens code actions, `Space f` formats, and `Space p` lists problems. Each is also a `:` command (`:hover`, `:definition`, `:references`, `:rename <new>`, `:codeaction`, `:format`, `:problems`).
