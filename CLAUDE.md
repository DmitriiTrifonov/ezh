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
- Keymaps: every editing behaviour gets a scenario test (start text + keys → expected text) that runs under both `vim` and `select` keymaps.
- Before finishing: `make check` and `gofmt -l .` must be clean.
