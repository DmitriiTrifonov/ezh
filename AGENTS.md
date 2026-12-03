# ezh — notes for Claude

- `docs/ARCHITECTURE.md` is the source of truth for design decisions (in Russian). Read the relevant section before changing a subsystem. When a decision changes, update the doc in the same change.
- Go 1.27, module `github.com/DmitriiTrifonov/ezh`. Code is in `internal/<pkg>`, one package per subsystem (doc section 2.2); `cmd/ezh` is the only binary.
- Roadmap milestones are M0–M8 (doc section 14). Work milestone by milestone; unimplemented CLI commands print their milestone.
- Hard rules:
  - Never write outside `config.Paths` (EZH_HOME); no XDG dirs, no global installs.
  - Editor state is owned by the `core` goroutine; other goroutines send messages or read immutable buffer snapshots, with no shared mutable state.
  - No allocations per frame in the render path.
  - CGO stays off until tree-sitter lands (M2), and then only behind a build tag (`notreesitter` = pure-Go build).
  - Size budget: binary <= 15 MB stripped (`make size`).
- Editing: `internal/edit` is the keymap-independent core (selections in the inclusive Kakoune model, motions, text objects, registers, undo via buffer snapshots). `internal/vim` only translates keys into calls to it.
- Editor shell (M0): `core` owns the open doc, keymap, view and : commands and renders into a `ui.Grid` (no terminal types); `client` is the only tcell user; `syntax` is the regex highlighter (cached per line). Keep the render path allocation-free: `TestRenderDoesNotAllocate` guards it. `client` tests drive the real loop on a tcell simulation screen; inject keys with `InjectKey`, since `InjectKeyBytes` hangs on control bytes in tcell v2.13.10.
- Client–server (M1): `internal/rpc` is the JSON-RPC 2.0 transport (one object per line), `internal/proto` the versioned wire types, `internal/server` owns the session, socket, pid file, core loop and Core API, and `client.Attach` paints `ui.frame` diffs. `client.Run` remains an in-process path for tests. Keep server-side core access on the core loop (`Session.run`/`Session.call`); handlers must not touch `core.Core` directly. Server integration tests set `EZH_HOME` to a temp dir and drive the real socket.
- Files: a session is named after its project folder; socket and pid live under `Paths.Run` (long sockets fall back to `$TMPDIR` with a pointer file, see `Paths.SocketPath`). `ezh [file]` starts `ezh serve --headless` as a detached process; `:detach` must never kill the session, `:q` does.
- Modules: `proxy.golang.org` is unreachable from `go` on the dev machine; fetch with `GOPROXY=direct`.
- Keymaps: every editing behaviour gets a scenario in `internal/vim/scenario_test.go` (start text + keys → expected text, with `|` for a cursor and `«»` for a selection) that runs under both `vim` and `select`. `TestRandomKeys` must stay green: it feeds random keys, checks for panics and selection invariants, and prints a minimized reproducer when it fails.
- Before finishing: `make check` and `gofmt -l .` must be clean.
