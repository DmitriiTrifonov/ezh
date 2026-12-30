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
