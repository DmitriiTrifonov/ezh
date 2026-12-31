# IDE shell & syntax highlighting

The command line accepts one initial file; open more inside the session:

```
:tabnew [file]       :tabnext       :tabprev       :tabclose
:vsplit [file]       :only          :wincmd h|l|w|c
:project             :search        :actions
:test [run|copy|rerun|stop|list|panel]
:shell <command>     # run a shell command in the project root (quotes optional)
:update              # install the latest GitHub release
:update go [tag]     # install the latest version (or release tag) with go install
                     # successful updates offer to restart and reconnect
:set number          :set nonumber
:set wrap            :set wrap=word  :set wrap=char  :set nowrap
:set breakindent     :set nobreakindent
:tile structure [side]  # dock the symbol outline (Space 2)
:set breadcrumbs       # symbol path bar above the editor (:set nobreadcrumbs hides it)
:help [topic]        # full manual; F1 / Space ? open a quick reference
```

`gt` and `gT` switch to the next and previous tab from Normal mode.

`Space 1..9` toggles tool windows (1 project, 2 structure, 3 problems, 4 git, 5 commit, 6 debug, 7 tests, 8 database, 9 agent), `Space e` toggles the project tree, `Space Space` opens Search Everywhere, and `Space a` opens Find Action. `Ctrl-w h/l/w/c` switches or closes editor splits. Tabs, the tree, palettes and split borders also work with the mouse; right-click opens a context menu. `F1` or `Space ?` opens a filterable quick reference, and `:help [topic]` opens the full manual in a scratch tab (`:q` closes it).

The left tool strip shows only icons (`▎`, icon, `│`) — no permanent shortcut digits. After `Space` arms the tile leader in a focused tool tile, each icon temporarily shows its `Space <n>` digit in place of the divider until the next key completes or cancels the leader. Right-clicking a tool-strip icon opens a menu with the tile name and its hotkey (`Project (Space 1)`), a state-aware toggle (`Open`/`Focus`/`Hide`) and dock-side actions (`Dock Left/Right/Bottom/Top`); right-clicking `✦` still opens the agent menu.

## Structure tile & breadcrumbs

`:tile structure [left|right|top|bottom]` (or `Space 2`, or the `≣` tool-strip icon) docks an outline of the active file's LSP symbols. Inside the tile: `j`/`k` select, `Enter` or click jumps to the symbol (focus stays in the tile), `l`/`Tab` collapses or expands a container, `h` moves to the parent or collapses it, `/` filters by name, `r` refreshes and `q` hides the tile. The symbol under the editor cursor is highlighted automatically. The default dock side is `[editor.tiles] structure` (`left`).

With `[editor] breadcrumbs = true` (or `:set breadcrumbs`) a `file › Type › Method` bar is drawn above the editor; click a segment to jump to that symbol or click the file name to open the symbol picker. `:set nobreadcrumbs` hides it again. The bar is disabled while the editor is split, because the structure tracks the active document only.

## Tree-sitter grammars

Install a grammar with `git` and a C compiler available in `PATH`:

```sh
bin/ezh grammar fetch go
```

Supported names are `go`, `rust`, `python`, `javascript`, `typescript`, `tsx`, `json`, `c`, `cpp`, `lua` and `linkerscript` (alias `ld`). Sources go to `$EZH_HOME/cache/grammars`, temporary compiler files to `$EZH_HOME/cache/tmp`, and the dynamic library and highlight query to `$EZH_HOME/grammars`. Nothing is installed globally.

## Implementation notes

- Editing model: `internal/edit` is the keymap-independent core (selections in the inclusive Kakoune model, motions, text objects, registers, undo via buffer snapshots); `internal/vim` only translates keys into calls to it. `Ctrl-c` copies a non-empty editor selection to the system clipboard and `+` register without leaving the current mode; without a selection it retains its normal/insert behavior. The local client maps macOS `Cmd-c/v` and Linux `Ctrl-Shift-c/v` to copy/paste; paste reads the OS clipboard and uses `Core.PasteText` or `input.paste_text`, including for ACP input.
- Core vs client rendering: `core` owns the open doc, keymap, view and `:` commands and renders into a `ui.Grid` (no terminal types); `client` is the only tcell user. Keep the render path allocation-free: `TestRenderDoesNotAllocate` guards it. `client` tests drive the real loop on a tcell simulation screen; inject keys with `InjectKey`, since `InjectKeyBytes` hangs on control bytes in tcell v2.13.10.
- Client–server (M1): `internal/rpc` is JSON-RPC 2.0 (one object per line), `internal/proto` holds versioned wire types, `internal/server` owns the session, socket, pid file, core loop and Core API, and `client.Attach` paints `ui.frame` diffs. A frame that has not been sent yet is merged with the next one (never replaced by a full frame), so a busy agent does not force full-screen repaints. `client.Run` remains an in-process path for tests. Keep server-side core access on the core loop (`Session.run`/`Session.call`); handlers must not touch `core.Core` directly. Server integration tests set `EZH_HOME` to a temp dir and drive the real socket.
- Syntax: `syntax.Document` switches between dynamically loaded tree-sitter grammars and the regex fallback. Tree-sitter parsing runs in the session's `serveSyntax` goroutine: the core records a `core.SyntaxRequest` (`TakeSyntaxRequest`) and installs spans with `SetSyntaxSpans`, so a keystroke never waits for a parse. Parsing is incremental (`tsAsync` keeps the previous tree, applies `InputEdit` from `diffEdit`, and is serialized by a mutex because `Document.Close` may run on the core); the regex backend computes a line once on demand. `Line` only reads cached spans and must stay allocation-free. `ezh grammar fetch` needs `git` and `cc` and writes only under `Paths.Cache`/`Paths.Grammars`.
- PTY sizing: agent PTYs tile beside editor tabs and vertical splits; resize visible PTYs outside the core loop. A PTY resize is never zero or wrapped (`term.Process.Resize` rejects sizes outside 1..65535).
- Tab strip: draws a `×` per tab (`tabCloseAt` → `closeTabIndex`; middle-click does the same and a dirty buffer refuses), scrolls with `tabTop` so the active tab stays visible, backfills earlier tabs after a close, and measures labels without allocating.
- Tool windows (M11): tiles are `core.terminalState` with a `kind` (`panelTerminal`, `panelProject`, `panelStructure`, `panelDebug`, `panelGit`, `panelChat`, `panelProblems`, `panelCommit`). `:tile project|structure|debug|git|chat|problems|commit [left|right|top|bottom]`, `:tile close <id>` and `:tile list` dock components beside agents in the same area, and `Space e`/`Space 2`/`Space b`/`Space g l`/`Space g c`/`Space p` open the project/structure/debug/git/commit/problems tiles. None of these components lives in the editor sidebar, full-screen overlay or palette anymore. Universal tile actions (`F10`, `Ctrl-q a/i/f/x`, `Ctrl`+right-click, `×`, collapsed chips) apply to every kind; closing a component hides it (reopenable), closing a PTY stops the agent, and `Esc`/`q` in the git tile close the view (the `×`/`Ctrl-q a` instead keep it in the collapsed bar).
- Tool window internals: PTY and ACP agents can be grouped into tabs per dock side (right-click `✦` or the `⚙ N agents` indicator); hidden tabs do not resize PTYs, and `core.chatSnapshots` preserves inactive ACP state. Opening another visible ACP chat groups it with the previous one. The ACP chat tile is keyed by the agent id, so its collapsed chip asks the server to `AgentShow` it and restore the transcript; mouse drag selects transcript text, `Ctrl-c`/right-click copies it to the system and ACP clipboards, `Ctrl-v` inserts the ACP clipboard into the input, and `Ctrl-c` without a selection cancels the running turn. The problems tile keeps its list in core; the commit tile's `Esc` cancels the draft while `×`/`Ctrl-q a` keep it, and `CommitSucceeded` removes the tile.
