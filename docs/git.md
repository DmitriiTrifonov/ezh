# Git

When the session's project belongs to a git worktree, the editor shows `+ ~ -` signs in the gutter, the branch and changed-file count in the status line, and inline blame at the end of the current line.

## Keybindings and commands

```
]c / [c              next / previous hunk
Space g s / r        stage / revert the hunk under the cursor
Space g f / u        stage / unstage the whole file
Space g d / c / l    diff / commit window / log
Space g b / t        inline blame / status
Space g m            merge view for conflict markers
:git branch [name]   list branches, or create and switch
:git checkout <b>    switch branch
:git stash [pop]     stash or restore changes
:git commit -m "…"   open the commit window with a prefilled message
:git merge           open the merge view for the active file
:git worktree add <path> [branch]
:diff <fileA> <fileB> compare two files on disk
:diff [refA] [refB]   compare two git refs (no args: worktree vs HEAD)
:diffthis             compare the active buffer with the file on disk
```

In the diff view `]h`/`[h` (or `]`/`[`) move between hunks, `Tab`/`v` toggle
between unified and side-by-side, `j`/`k`/`PgUp`/`PgDn` scroll and `q`/`Esc`
close it. The view is read-only: it never changes the buffer, so it is safe to
use with unsaved edits or during an external-edit conflict. Comparing two files
or a buffer against disk works outside a git repository too; comparing refs
needs one. It can also be opened from the git tile (right-click a branch →
“Compare with <current>”) and from the project tree (right-click a file →
“Diff with HEAD”).

In the commit window `Space` toggles a file, `a` toggles all, `Tab` moves to the message, `Ctrl-s` commits and `Ctrl-a` toggles amend. In the log, `j`/`k` select a commit and `Enter` opens its patch; `Esc` returns. A conflicting file opens the merge view from the git status palette with `Enter`; there `o` takes ours, `t` theirs, `b` both, `u` undoes a choice, `n`/`p` move between conflicts, and `Ctrl-s` applies the result, saves the file and stages it. Closing the view without `Ctrl-s` leaves the buffer untouched. Git commands run asynchronously in the session: the editor never waits for the CLI, and the branch update still appears after an agent stages or commits through the API.

`git.status`, `git.diff`, `git.stage` and `git.commit` are available to agents through the Core API; `ezh mcp` exposes them as `git_status`, `git_diff`, `git_stage` and `git_commit`.

Diffs are computed in the session off the core goroutine (`git diff` for refs, plain file reads for `:diff`/`:diffthis`), so opening a comparison never blocks editing.

## git mergetool

`ezh mergetool` opens the same 3-way view from `git mergetool`. It accepts either one merged file or git's `$LOCAL $BASE $REMOTE $MERGED` order. The editor runs in the project session, so the session (with its buffers and agents) survives after the tool exits. Once the saved file has no conflict markers left, the TUI closes by itself, the file is staged and the command exits with code 0; detaching with conflicts still present exits with 1.

```sh
git config --global merge.tool ezh
git config --global mergetool.ezh.cmd 'ezh mergetool "$LOCAL" "$BASE" "$REMOTE" "$MERGED"'
git config --global mergetool.ezh.trustExitCode true
```

## Implementation notes

- Ownership and diff bases: `internal/git` owns the CLI wrappers and hunk model; the core only records `core.GitRequest` and renders status/diffs, while `internal/server/git.go` runs commands off the core goroutine. Gutter marks compare the worktree with HEAD; hunk stage/revert uses the worktree-vs-index diff. Keep `git.status`/`git.diff`/`git.stage`/`git.commit` and their MCP tools in step with the editor commands.
- Conflicts: `internal/merge` parses marker text for the ours|result|theirs view; `core` only sends a stage request after the resolved file is saved.
- Mergetool internals: `ezh mergetool` starts/attaches the project session and asks it to open the merge view through the `ui.merge` Core API method (`core.OpenMerge`). A fsnotify watcher closes the TUI once the file is saved without markers; the CLI then stages the file and exits 0, or exits 1 when the user detaches with conflicts. Tests replace `attachTUI` and drive a real server and git repository.
