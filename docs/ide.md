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
:help [topic]        # full manual; F1 / Space ? open a quick reference
```

`gt` and `gT` switch to the next and previous tab from Normal mode.

`Space e` toggles the project tree, `Space Space` opens Search Everywhere, and `Space a` opens Find Action. `Space 1`–`Space 9` toggle the docked tool windows in the spirit of IDEA: `1` project tree, `3` problems, `4` git log, `5` commit, `6` debug, `7` tests, `8` database, `9` agent chat/terminal (slot `2` is reserved for the not-yet-implemented structure view). A hidden window opens and focuses, a visible one focuses, a focused one hides; the digits also work from a focused tile that does not use Space for its own input. `Ctrl-w h/l/w/c` switches or closes editor splits. Tabs, the tree, palettes and split borders also work with the mouse; right-click opens a context menu. `F1` or `Space ?` opens a filterable quick reference, and `:help [topic]` opens the full manual in a scratch tab (`:q` closes it).

## Tree-sitter grammars

Install a grammar with `git` and a C compiler available in `PATH`:

```sh
bin/ezh grammar fetch go
```

Supported names are `go`, `rust`, `python`, `javascript`, `typescript`, `tsx`, `json`, `c`, `cpp`, `lua` and `linkerscript` (alias `ld`). Sources go to `$EZH_HOME/cache/grammars`, temporary compiler files to `$EZH_HOME/cache/tmp`, and the dynamic library and highlight query to `$EZH_HOME/grammars`. Nothing is installed globally.
