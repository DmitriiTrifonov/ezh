# ACP agents

ezh is a full ACP (Agent Client Protocol) client: it speaks JSON-RPC 2.0 over
stdio with any ACP-compatible agent (`internal/acp`), while the session, its
transcript and the permission queue live on the server (`internal/server/acp.go`).
The chat opens in the shared chat tile, so hiding the tile or detaching the
TUI never loses the conversation — `:agent show <id>` or `ezh agent show <id>`
reopens it. ezh does not advertise the `fs` or `terminal` client capabilities:
the agent works with files in its own `cwd`, while ezh owns only the chat,
questions and permissions.

For the general agent overview (MCP bridge, PTY panels, diff reviews) see
[agents.md](agents.md); for the Pi-specific JSONL protocol see
[pi-rpc.md](pi-rpc.md).

## Starting an ACP agent

```sh
ezh agent acp [--session <name>] [--no-attach] [--worktree <branch>] \
    [--permissions ask|semi|auto] -- <command> [args...]
```

From the editor the same thing is `:agent acp -- <command>`. Known CLIs have
presets — a preset only expands an explicit name, there is no built-in
default, and an explicit command always wins:

```text
:agent acp kimi          kimi acp
:agent acp antigravity   agy acp      (alias: :agent acp agy)
:agent acp opencode      opencode acp
```

`--worktree <branch>` creates a git worktree under
`state/worktrees/<session>/` and runs the agent there; the branch is left
behind for review after the agent exits.

## The chat window

The chat tile renders markdown: headings, lists, quotes, code fences with
syntax highlighting, GFM tables, bold/italic/inline code and clickable links.
A file link opens the file in the editor tab (`#L42`, `:42:5` and `#heading`
suffixes work); external `http(s)://`/`mailto:` links open on the client.

- `Enter` sends; `Shift-Enter`/`Alt-Enter` insert a newline. While the agent
  is busy, `Enter` queues the message as a follow-up (see below).
- `Esc` closes the tile while the agent keeps running; `×`/`Ctrl-q x` stop it.
- Drag selects transcript text; `Ctrl-c` or right-click copies it to the
  system and the internal ACP clipboard; `Ctrl-v` inserts the internal
  clipboard into the input. Without a selection `Ctrl-c` cancels the turn and
  drops the queued follow-ups.
- `Ctrl-g` toggles a full Vim editing mode for the input.

`agents.md` lists every tile and panel action.

## Slash commands

```text
/clear             start a fresh ACP session in the same process and tile
/compact [notes]   ask the agent to compact the conversation
                   (/compress is an alias)
/usage             print a non-blocking usage snapshot (works while busy)
/model [name]      switch the model (interactive picker without an argument)
/effort [level]    switch the thinking level (/thinking works too)
/steer <message>   cancel the running turn and send the message next,
                   ahead of any queued follow-ups
/followup <msg>    queue a message for the next turn (same as Enter while busy)
/queue clear       drop the queued follow-ups without touching the active turn
```

`/clear` calls ACP `session/new` in the same process with the same `cwd`,
then clears the local transcript and resets the session stats; the agent id,
tile and permissions are kept. `/usage` prints the current state
(`idle`/`working`/`compacting`), model, context fill and cost reported by the
agent, plus turn and compaction counts. For Antigravity (`agy acp`) it
additionally fetches the account quota with `agy usage --json` (5s timeout,
never blocks the running turn). `/model` and `/effort` switch a live session
through `session/set_config_option` (with a `session/set_model` fallback for
agents that only expose models).

## Follow-up queue and steer

ACP `session/prompt` is one synchronous turn with no native mid-turn steer,
so ezh implements both sides:

- **Follow-up queue (default).** Submitting a message while the agent is busy
  appends it to a per-agent FIFO queue (`you (queued): <message>` in the
  transcript) and the chat status shows `working · queued: N`. Each queued
  message is sent as the next `session/prompt` automatically, in order, as
  soon as the current turn returns. `/queue clear` drops the queue without
  touching the active turn; `Ctrl-c` cancels the turn and drops the queue.
- **Steer (explicit).** `/steer <message>` sends ACP `session/cancel`, waits
  briefly (up to 5s) for the turn to stop, and sends the steering message as
  the next prompt ahead of any queued follow-ups. If the agent ignores the
  cancel, the message stays at the front of the pipeline and goes out when
  the turn ends instead of racing a second prompt. Closing or exiting the
  agent clears the queue.

## Permissions

ACP agents edit files on their own, so their `session/request_permission`
requests are answered by a separate policy instead of the Core API policy:

```toml
[agents.acp]
permissions = "ask"        # ask | semi | auto
auto_approve = ["read", "search", "think"]   # kinds semi mode trusts
debug = true               # log incoming ACP messages to state/agents/<id>.log
```

- `ask` (default) shows every request in the approvals window: `y` allows,
  `n` rejects, `a` allows and switches the session to `auto`, `s` allows and
  switches to `semi`, `Ctrl-c` cancels the turn and answers `cancelled`.
- `semi` answers the listed tool kinds without asking (default: `read`,
  `search`, `think`) and asks for everything else.
- `auto` allows any request the agent offers an allow option for. Switching
  to `auto` also accepts and closes the diffs the agent accumulated before
  the switch; other agents' changesets stay untouched.

In a filesystem diff review opened for an ACP agent, pressing `a` or clicking
`[Auto session]` accepts pending diffs and disables diff review for the rest of
this session without changing the agent's ACP tool permission mode (`ask` or
`semi` stays active). Running `:agent permissions [<id>] ask|semi` restores
diff review. Project-wide watching for unopened agent edits is skipped when ezh
is started directly in `$HOME` or `/` and ignores runtime/state directories
(`.local`, `.config`, `.state`, `.cache`, `.ezh`, `.spannercg` and `EZH_HOME`).

The mode can be overridden per run (`--permissions`), switched at runtime
with `:agent permissions [<id>] ask|semi|auto` (no id: the last opened ACP
chat) or `ezh agent permissions <id> <mode>`. Auto-approved requests are
written to the chat transcript and the agent journal. Requests with a choice
of options are never auto-approved — they open the interactive question
window below. The `[agents.acp]` section is not read from `.ezh.toml`: a
repository must not carry auto-approvals.

## Questions and elicitation

Agents can ask questions through `ui.ask`, ACP `elicitation/create` (form
mode) and choice-style `session/request_permission`. All of them share the
"Agent asks" queue: single/multi select, booleans and text/number inputs keep
the field order from the JSON schema; navigate with arrows/`j`/`k`, `1..9`,
`Space` (checkboxes), `Tab`/`Shift-Tab` between form fields, `Enter` to
confirm, `Esc` to cancel, or click. Every choice list ends with
"Other (type custom answer)". Questions and their answers are recorded in
the transcript and the agent journal, and the windows survive detach.

## Logs

- Agent action journal: `state/agents/<id>.jsonl`, opened with `:agent log <id>`.
- Raw protocol log (`<- ...` lines) with `[agents.acp] debug = true`:
  `state/agents/<id>.log`.