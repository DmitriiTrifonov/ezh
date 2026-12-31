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

## Implementation notes

- Ownership: `internal/lsp` owns stdio framing, document sync and one client per language × workspace root; `internal/config` has the built-in `[languages]` table. The core only records `LSPRequest`s and renders results; `internal/server/lsp.go` drains them off the core goroutine and applies workspace edits. Language servers must never be started or waited on inside the core loop.
- Positions: LSP wire positions are UTF-16 and must go through `lsp.PositionForOffset`/`OffsetForPosition`; proto/UI positions are 1-based character columns. Semantic tokens are UTF-16 too and must go through `byteOffsetForUTF16`.
- Completion-adjacent features: signature help (`LSPSignature`) is requested when `(` or `,` is typed in insert mode and drawn as a popup; like completion it drops stale responses by generation, version and offset. Inlay hints (`LSPInlayHints`, `[editor] inlay_hints`) are requested on tab load and save; they shift the text, so `displayCol`, `hit` and `renderEditor` must all count them consistently, and `lineHints` ignores hints from an older buffer version.
- Symbols and calls: symbols (`LSPDocumentSymbols`/`LSPWorkspaceSymbols`, `Space o`/`:symbols`, `Space s`/`:symbols <query>`) reuse the locations palette; `parseSymbols` flattens both hierarchical `DocumentSymbol` and flat `SymbolInformation` responses. The Structure tile (`LSPStructureSymbols`) refreshes document symbols through the coalescing background LSP queue. Call hierarchy (`LSPCallers`, `:calls`, `:calls out`) runs `prepareCallHierarchy` and then `incomingCalls`/`outgoingCalls` in the server and shows the result in the locations palette; `CallItem.Data` is echoed back unchanged.
- Semantic tokens: `LSPDocumentSemantics` (`:lsp tokens`) overrides the tree-sitter/regex spans in `renderEditor`; stale tokens are hidden by buffer version.
- Queues and capabilities: explicit LSP requests go to `lsp.reqs`, optional refreshes (inlay hints, semantic tokens) to the coalescing `lsp.bgReqs`, so background work never delays completion/hover and never runs inside the split renderer (which calls `loadTab` directly). All these features check the server capabilities before requesting, so an LSP that does not support them is never queried. `ezh lsp install` writes only under `Paths.LSP`/`Paths.Cache`; `EZH_LSP_REAL=1 go test ./internal/server -run TestRealGoLS` checks a real gopls when it is installed.
