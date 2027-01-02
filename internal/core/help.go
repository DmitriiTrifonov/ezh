package core

import (
	"fmt"
	"strings"

	"github.com/DmitriiTrifonov/ezh/internal/edit"
	"github.com/DmitriiTrifonov/ezh/internal/vim"
)

// openQuickHelp shows a compact shortcut reference over the editor. F1 and
// Space ? use it; :help opens the full help buffer.
func (c *Core) openQuickHelp() {
	c.palette = paletteState{kind: paletteHelp, width: 76}
	c.palette.all = append(c.palette.all, quickHelp...)
	c.palette.items = append(c.palette.items, c.palette.all...)
	c.info("quick help: type to filter, Enter/Esc closes, :help for the manual")
}

var quickHelp = []paletteItem{
	{label: "F1 / Space ?", detail: "this quick reference"},
	{label: ":help", detail: "full manual in a scratch tab"},
	{label: "i a o O / Esc", detail: "insert before/after/new line / back to normal"},
	{label: "h j k l w b e", detail: "move; next/previous word"},
	{label: "d c y p", detail: "delete / change / yank / put"},
	{label: "v V Ctrl-v", detail: "visual, linewise and block selection"},
	{label: "u / Ctrl-r", detail: "undo / redo"},
	{label: "/ n N", detail: "search and repeat"},
	{label: "gg / G", detail: "file start / end"},
	{label: "Ctrl-w h l / c", detail: "switch / close vertical split"},
	{label: "gt gT / :tabnew :tabclose", detail: "next / previous, open / close tab"},
	{label: "Space e", detail: "project tree"},
	{label: "Space 1..9", detail: "toggle tool window: 1 project · 2 structure · 3 problems · 4 git · 5 commit · 6 debug · 7 tests · 8 db · 9 agent"},
	{label: "Space Space / Space a", detail: "Search Everywhere / Find Action"},
	{label: "Ctrl-Space / Tab", detail: "complete / accept"},
	{label: "K / Space d / Space r", detail: "hover / definition / references"},
	{label: "Space n / Space c / Space f", detail: "rename / code actions / format"},
	{label: "Space p", detail: "problems"},
	{label: "Space m / :preview", detail: "toggle Markdown preview"},
	{label: "Space g t / s / r", detail: "git status / stage hunk / revert hunk"},
	{label: "]c / [c", detail: "next / previous git hunk"},
	{label: ":diff a b / :diffthis", detail: "diff two files or refs / buffer vs disk"},
	{label: "Space g c / l / d", detail: "commit window / log / diff"},
	{label: "Space g m", detail: "3-way merge of conflict markers"},
	{label: "F5 / F9 / F10 / F11", detail: "debug / breakpoint / step over / step into"},
	{label: "Shift-F5 / Shift-F11", detail: "stop debugging / step out"},
	{label: "Space b / :debug", detail: "debug panel / debugger commands"},
	{label: ":test / gutter ▶", detail: "run test or shell script (right-click ▶ copies command)"},
	{label: ":shell <cmd>", detail: "run shell command in output panel"},
	{label: ":update [go [tag]]", detail: "update via GitHub release or go install"},
	{label: ":db / :db help", detail: "database tile / connection help"},
	{label: "Space i / :agent", detail: "agent panels / run an agent"},
	{label: "Ctrl-q d / :detach", detail: "detach the client; session keeps running"},
	{label: ":plugins", detail: "list loaded plugin commands"},
	{label: ":set scroll=free|cursor", detail: "mouse wheel behavior (saved to config)"},
	{label: ":w / :q", detail: "save / quit"},
}

// openHelp opens the built-in help buffer, or jumps to a section when it is
// already open. The buffer is an ordinary scratch tab: vim motions, search
// and :q work, but there is no file to save.
func (c *Core) openHelp(topic string) {
	c.syncTab()
	for i, t := range c.tabs {
		if t.help {
			c.switchTab(i)
			c.showHelp(t, topic)
			return
		}
	}
	d, _, err := openDoc("")
	if err != nil {
		c.fail(err.Error())
		return
	}
	d.Name = "[help]"
	km, err := vim.New(c.cfg.Keys, d.ed)
	if err != nil {
		c.fail(err.Error())
		return
	}
	c.syncTab()
	previous := c.activeTab
	c.tabs = append(c.tabs, &tabState{doc: d, km: km, help: true})
	index := len(c.tabs) - 1
	if c.splitValid() {
		if previous == c.splitLeft {
			c.splitLeft = index
		} else if previous == c.splitRight {
			c.splitRight = index
		}
	}
	c.loadTab(index)
	c.showHelp(c.tabs[index], topic)
	if topic == "" {
		c.info("help: j/k scrolls, :q closes")
	}
}

func (c *Core) showHelp(t *tabState, topic string) {
	if t.helpKey != c.km.Name() || t.doc.buf.Len() == 0 {
		_ = t.doc.reload([]byte(helpText(c.km.Name())))
		t.doc.syncSyntax()
		t.helpKey = c.km.Name()
	}
	t.top, t.left = 0, 0
	t.doc.ed.SetSels([]edit.Range{edit.Cursor(0)})
	if topic != "" {
		c.jumpHelp(t, topic)
	}
	c.follow()
}

// jumpHelp puts the cursor on the section heading for topic. Unknown topics
// show the first lines and a message.
func (c *Core) jumpHelp(t *tabState, topic string) {
	section := helpSection(topic)
	s := t.doc.ed.Text()
	for line := 0; line <= edit.LastLine(s); line++ {
		start, _ := s.LineStart(line)
		end, _ := s.LineEnd(line)
		text := strings.ToLower(string(s.Slice(start, end)))
		if strings.HasPrefix(text, "## ") && strings.Contains(text, strings.ToLower(section)) {
			t.doc.ed.SetSels([]edit.Range{edit.Cursor(start)})
			t.top = max(line-1, 0)
			return
		}
	}
	c.info("no help topic " + topic + "; use :help for the contents")
}

func helpSection(topic string) string {
	switch strings.ToLower(strings.TrimSpace(topic)) {
	case "lsp", "language", "languages", "servers":
		return "Language servers"
	case "agent", "agents":
		return "Agents"
	case "key", "keys", "edit", "editing", "vim":
		return "Editing"
	case "project", "tabs", "split", "splits", "files":
		return "Project and tabs"
	case "mouse":
		return "Mouse"
	case "git", "diff", "commit", "blame", "log":
		return "Git"
	case "debug", "debugger", "dap", "breakpoint", "breakpoints":
		return "Debugging"
	case "test", "tests":
		return "Testing"
	case "db", "database", "databases", "connection", "connections", "sql":
		return "Databases"
	case "plugin", "plugins":
		return "Plugins"
	case "commands", "command":
		return "Commands"
	case "mcp":
		return "Agents"
	default:
		return topic
	}
}

func helpText(keymap string) string {
	var b strings.Builder
	b.WriteString(`ezh help
========

This is a scratch buffer: j/k scroll, Ctrl-d/Ctrl-u page, :q closes it.
:help <topic> jumps to a section. F1 or Space ? opens a compact quick
reference; :shortcuts does the same.

## Quick reference
----------------
  F1 / Space ?          compact shortcut list
  :help                 this manual
  :help lsp|agents|keys jump to a section
  :q                    close this buffer (or quit when it is the only one)

## Editing
---------
Keymap: ` + keymap + ` ([editor] keys = "vim" | "select", or :keys vim|select).
Normal, Insert, Visual, Visual-Line, Visual-Block, Replace and Command modes.
Vim operators, motions, text objects, registers, . and :s work on one
selection-based core; the select keymap uses the same motions and operators.

  i a o O       insert before / after / new line
  v V Ctrl-v    visual, linewise and block selection
  d c y p       delete, change, yank, put
  Cmd-c / Ctrl-Shift-c  copy selection (macOS / Linux)
  Cmd-v / Ctrl-Shift-v  paste system clipboard (macOS / Linux)
  / n N                search (normal mode)
  u Ctrl-r      undo and redo
  gg G 0 $      file and line boundaries
  gj gk         move by wrapped visual line (:set wrap|wrap=word|wrap=char|nowrap)
  Ctrl-w h/l    switch vertical splits
  Ctrl-w c      close the split

## Testing
-------
Runnable tests in Go, Rust, Python and JS/TS — and shell scripts on line 1 —
show a ▶ play button in the gutter. Left-click ▶ to run in the Tests tool window;
right-click ▶ to open a menu to run it or copy the command for your terminal.

  :test [run]           run the test at the cursor
  :test copy            copy the terminal command for the test at the cursor
  :test rerun           rerun the last test
  :test list            pick a test in the current file
  :test stop            stop the running test
  :tile test [side]     open or dock the Tests panel
  :shell <command>      run a shell command in the project root (quotes optional)
  :update               install the latest GitHub release with install.sh
  :update go [tag]      install the latest version (or release tag) with go install

Updates stream output to the Tests panel. After a successful update, ezh offers
to restart and reconnect attached clients. Save unsaved files before restarting.

## Project and tabs
------------------
  :tabnew [file]     open a file in a new tab
  gt / gT            next / previous tab
  :tabnext/:tabprev  cycle tabs
  :tabclose          close the active tab
  :vsplit [file]     open a vertical split
  :only              close the split
  Space e            toggle the project tree
  Space 1..9         toggle tool windows: 1 project · 2 structure · 3 problems
                     4 git · 5 commit · 6 debug · 7 tests · 8 database · 9 agent
                     (hidden opens and focuses, visible focuses, focused hides)
  Space Space        Search Everywhere (files and actions)
  Space a            Find Action

Tabs, the project tree, palettes and split borders work with the mouse too.

## Markdown
---------
  Space m / :preview    toggle formatted preview for a Markdown file
  Preview / Source      status-bar buttons do the same
  q / Esc               return to the Markdown source
  j k / PgUp PgDn       scroll the preview (arrows and the wheel work too)

## Language servers
------------------
Servers start lazily for the languages in [languages] and one workspace root.
Diagnostics appear as gutter markers, underlines and an E/W counter.

  Ctrl-Space / Ctrl-x   complete in insert mode, Tab accepts
  K                     hover
  Space o               outline: symbols of the current file
  Space s               search symbols across the workspace
  :tile structure [side] open or dock the Structure outline tile (Space 2)
  :set breadcrumbs      show the symbol path bar above the editor
  :set nobreadcrumbs    hide it again ([editor] breadcrumbs in config.toml)
  :calls [out]          callers (or callees with "out") of the symbol
  Space d               go to definition
  Space r               find references
  Space n               rename (:rename <new name>)
  Space c / Alt-Enter   code actions
  Space f               format the document
  Space p               list problems
  :lsp status           show running servers
  :lsp hints            refresh inlay hints (:set inlayhints|noinlayhints)
  :lsp tokens           refresh semantic highlighting

` + lspConfigHelp() + `
## Agents
--------
  :agent run -- <cmd>   start an agent CLI in a PTY panel
  :agent acp -- <cmd>   start an ACP agent and open its chat window
  :agent acp kimi       start kimi acp in a chat window
  :agent acp --permissions ask|semi|auto -- <cmd>
                        answer ACP tool permissions automatically
  :agent antigravity    start Antigravity CLI (agy) in a panel
  :agent agy            alias for :agent antigravity
  :agent acp antigravity  start agy acp in a chat window
  :agent acp agy        alias for the ACP form
  :agent acp opencode   start opencode acp in a chat window
  :agent rpc -- <cmd>   start a Pi-style JSONL RPC agent in a chat window
  :agent rpc pi         start pi --mode rpc in a chat window
  :agent pi             start Pi CLI (pi) in a panel
  :agent permissions [<id>] ask|semi|auto
                        switch ACP permissions or PTY/RPC diff review (ask/auto)
  :agent list/show/close <id>
  :agent log <id>       open the structured action log
  :agent review [id]    review proposed changes; several files open a list
  :agent tile left|right|top|bottom
  :agent resize <cells>, :agent hide, :agent focus
  :agent full           expand the focused panel to the whole screen
  Space i               focus/cycle agent panels or open the list
  Right-click ✦ / ⚙     switch agents or group them into tabs by dock side
  Right-click tab/status  attach to tabs or detach into a separate tile
  F10                   return to the editor, panel stays visible
  Ctrl-q i/a/f/d        cycle / hide / full screen / detach client

In an ACP chat window Enter sends the prompt, Shift-Enter or Alt-Enter inserts
a newline and Esc closes the window while the agent keeps running. Drag selects
transcript text; Ctrl-c or right-click copies it, and Ctrl-v inserts the copied
text into the input. Without a selection, Ctrl-c cancels the turn. Use Cmd-c/v
on macOS or Ctrl-Shift-c/v on Linux for the system clipboard. Bracketed paste
from the terminal also inserts directly into the input.
The /clear command clears the agent context and visible transcript. Permission
requests use the same approvals window as MCP agents: y allows, n rejects. When
the request offers allow_always or reject_always, every option is listed under
the entry and a number key (1-9) picks one; the agent journal records the
decision as allowed, allowed-always, rejected or rejected-always. Set
[agents.acp] permissions = "ask" (default), "semi" or "auto" in config.toml,
or pass --permissions on :agent acp. Semi mode approves read-only tool kinds
(auto_approve, by default read, search and think) without asking; auto mode
approves every request the agent offers an allow option for. A running agent
can be switched with :agent permissions [<id>] ask|semi|auto (without an id it
targets the chat opened last). In an ACP approval, "a" allows the request and
switches that agent to auto, while "s" allows it and switches to semi.
For a PTY, auto accepts pending and future file diffs only for this session;
ask restores review. In a diff review for a PTY, ACP or Pi RPC agent, "a" or
[Auto session] accepts pending diffs and disables diff review for this session
(for ACP, tool permission prompts keep their ask/semi mode; :agent permissions
ask|semi restores diff review). Without an id, the focused PTY is targeted.
This does not answer permission prompts inside a PTY application itself.

` + agentHelpText() + `
## Git
---
The session opens the worktree once a buffer is inside a git repository.
Gutter signs show worktree changes against HEAD: + added, ~ modified,
- deleted. Status shows the branch, ahead/behind and the changed-file count.

When an agent's proposed changes are pending for the active file, a second
gutter column shows the same +, ~ and - signs against the agent's baseline.

  ]c / [c            next / previous change
  Space g s          stage the hunk under the cursor
  Space g r          revert the hunk under the cursor
  Space g f / u      stage / unstage the whole file
  Space g d          diff of the active file
  Space g c          commit window: Space/checkbox toggles a file, click its
                     name for diff, Tab edits the message, Ctrl-s commits,
                     Ctrl-a toggles --amend
  Space g l          git tile (Log & Branches with toolbar buttons for
                     Fetch, Pull, Push, +Branch, Commit, Stash, Pop;
                     Enter shows a commit or checks out a branch,
                     right-click opens branch/commit actions)
  Space g b          toggle inline blame of the current line
  Space g t          status: Enter opens a changed file
  Space g m          merge view for conflict markers: o ours, t theirs,
                     b both, u undo, n/p move, Ctrl-s apply & stage
  :git fetch / pull / push
  :git branch [name [base]]  list branches, or create branch (from base)
  :git branch -d|-D <name>   delete a local branch
  :git checkout <b>  switch branch (tracks remote branches automatically)
  :git merge <branch>        merge branch into HEAD (no arg: merge view)
  :git rebase <branch>       rebase current branch onto branch
  :git stash / :git stash pop
  :git worktree add <path> [branch]
  :git commit [message]
  :git merge         open the 3-way merge view for the active file

The general diff view compares any two files, two git refs or the active
buffer against the file on disk. It never changes the buffer, so it is safe
during an external-edit conflict.

  :diff <fileA> <fileB>   compare two files on disk
  :diff <refA> <refB>     compare two git refs/branches (no args: worktree
                          vs HEAD; one arg: that ref vs the worktree)
  :diffthis               compare the active buffer with the file on disk
  ]h / [h (or ] / [)      next / previous hunk
  Tab / v                 toggle unified and side-by-side
  j k / PgUp PgDn         scroll
  q / Esc                 close the diff view

Git commands run in the session, never on the core goroutine. The same
status, diff, stage and commit operations are available to agents through
the Core API and MCP (` + "`git.status`" + `, ` + "`git.diff`" + `, ` + "`git.stage`" + `, ` + "`git.commit`" + `).

## Databases
---------
The Database tile (:db) wraps psql, mysql and sqlite3: SQL goes on stdin,
never through a shell. Connections live in config.toml under
[databases.<name>]; passwords are never stored there — use url_env,
environment variables or the CLI's own credential files.

  :db                 open the database tile
  :db list            list configured connections
  :db use <name>      connect to a configured database
  :db query <sql>     run a query
  :db schema          list tables and columns (r refreshes)
  :db history         query history from this session
  :db cancel          kill a running query (Ctrl-c in the tile)
  :db help            this section (? in the tile works too)

Any number of connections may share a driver — each [databases.<name>]
section is independent; switch with :db use <name> or Enter in the
Connections tab.

Postgres runs through psql; connect with a URL or libpq settings:

  [databases.dev]
  driver = "postgres"
  url_env = "DEV_DATABASE_URL"   # postgres://user:pass@host:5432/mydb

  [databases.prod]
  driver = "postgres"            # a second postgres, by libpq settings
  host = "prod.example.com"
  port = 5432
  user = "prod"
  database = "prod"
  # read_only = true and timeout = "30s" are optional

MySQL runs through mysql with host/port/user/database; the password comes
from ~/.my.cnf or MYSQL_PWD, never from config.toml:

  [databases.app]
  driver = "mysql"
  host = "localhost"
  port = 3306
  user = "app"
  database = "app"

SQLite runs through sqlite3; the path is relative to the project root and
must exist:

  [databases.local]
  driver = "sqlite"
  path = "app.db"
  # read_only = true opens it with -readonly

Results are capped at 1000 rows and 200 columns (marked truncated);
y/Ctrl-c copy a row as TSV, Ctrl-c without a result cancels a query.

## Debugging
---------
Go uses Delve out of the box: [debuggers.go] with command ["dlv", "dap"].
Other languages are added with [debuggers.<name>] (extensions, command,
transport stdio|tcp, request launch|attach and launch arguments).

  F5                  start, or continue when paused
  Shift-F5            stop the session and the debuggee
  F9 / :break         toggle a breakpoint on the cursor line
  F10 / F11           step over / step into
  Shift-F11           step out
  Space b             show, focus or hide the debug panel
  :debug start [program]
  :debug stop|continue|pause|over|into|out
  :debug breakpoints|output|eval <expr>
  :break [list|clear|add|delete] [line]

Breakpoints appear as red dots in the gutter; the paused line is marked
with ▶. The debug panel lists frames first, then the scopes of the current
frame. j/k moves, Enter selects a frame or expands a value, h collapses it.
The same operations are available to agents through debug.* and MCP.

## Plugins
--------
Plugins are installed from git into $EZH_HOME/plugins and pinned by commit
in $EZH_HOME/config/plugins.lock. A Lua plugin registers commands and keys;
a process plugin connects to the same Core API as agents.

  ezh plugin add github.com/user/repo@v1.2.0
  ezh plugin add --yes ./local-plugin
  ezh plugin list
  ezh plugin update [name]
  ezh plugin rm name
  ezh plugin sync           match [plugins] install in config.toml

  :plugins                  list loaded plugin commands

Lua API (capabilities in plugin.toml are enforced):

  ezh.command(name, fn [, detail])
  ezh.map("n"|"i"|"v"|"V", key, command)
  ezh.on("buffer.changed"|"buffer.saved", fn)
  ezh.buffer([path])        { path, name, text, dirty, version }
  ezh.edit(version, start, end, text [, path])
  ezh.save([path]), ezh.open(path), ezh.reveal(path, line, col)
  ezh.panel(title, text), ezh.notify(text), ezh.task(name)
  ezh.read_data(name), ezh.write_data(name, text), ezh.data_path()

Process plugins receive EZH_SESSION, EZH_SOCKET, EZH_PLUGIN and
EZH_PLUGIN_DATA in their environment and talk JSON-RPC to the session.

## Mouse
-------
Click puts the cursor, drag selects, double/triple click selects a word or
line, the wheel scrolls under the pointer. In an agent panel that enables
mouse reporting the wheel goes to the agent app instead, so full-screen TUIs
scroll their own transcript. Right-click opens the context menu, split borders
resize by dragging. :set mouse=off hands the pointer back to the terminal
for native text selection; :set mouse=on captures it again. The first wheel
scroll asks whether the next key should return to the cursor or scrolling
should stay free. The choice is saved as editor.mouse_scroll in config.toml;
change it with :set scroll=cursor or :set scroll=free.

## Commands
----------
`)
	seen := make(map[string]bool, len(editorActions))
	for _, action := range editorActions {
		command := ":" + strings.TrimSpace(action.command)
		if action.command == "" || seen[command] {
			continue
		}
		seen[command] = true
		fmt.Fprintf(&b, "  %-24s %s\n", command, action.detail)
	}
	b.WriteString(`  :w [file]                write the buffer
  :q / :q!                 quit / discard changes
  :e [file]                reload from disk, or edit another file
  :buffers                 list open tabs
  :help [topic]            this screen
  :plugins                 list loaded plugin commands
  :detach                  detach the TUI; the session keeps running
`)
	return b.String()
}

func lspConfigHelp() string {
	return `Override a command or add a language in config.toml:

  [languages.go]
  command = ["gopls"]

  [languages.zig]
  extensions = [".zig"]
  root_markers = ["build.zig"]
  command = ["zls"]
  language_id = "zig"

Install a server under $EZH_HOME from a shell, then restart the session:
  ezh lsp install gopls
  ezh lsp install rust-analyzer
  ezh lsp status

`
}

func agentHelpText() string {
	return `Configure a default command in config.toml:

  [agents]
  default = ["kimi", "--continue"]

Known CLIs have short names: :agent antigravity (or :agent agy)
runs agy, and :agent acp antigravity (or :agent acp agy) runs
agy acp. :agent acp opencode runs opencode acp. :agent pi runs
pi, and :agent rpc pi runs pi --mode rpc. A preset only
expands an explicit name; there is no built-in default, and an
explicit command always wins.
`
}
