# Pi RPC agents

`internal/pirpc` implements the Pi coding agent's JSONL RPC protocol over
stdin/stdout (`pi --mode rpc`). A Pi conversation runs in the same chat tile
as ACP chats (`agent.Info.Kind = "rpc"`), and its transcript lives on the
server, so hiding the tile or detaching the TUI never loses history. On
shutdown ezh closes stdin first so Pi can exit in an orderly way.

For the general agent overview see [agents.md](agents.md); for the ACP
protocol see [acp.md](acp.md).

## Starting

```sh
ezh agent rpc [--session <name>] [--no-attach] [--worktree <branch>] \
    [--permissions ask|auto] -- <command> [args...]
```

The preset `pi` expands to `pi --mode rpc`; extra arguments are appended
without duplicating the mode flag:

```text
:agent rpc pi                          pi --mode rpc
:agent rpc pi --no-session             pi --mode rpc --no-session
:agent rpc -- pi --mode rpc --no-session
```

The agent receives `EZH_SESSION` and `EZH_AGENT_ID` in its environment.
`--worktree <branch>` runs the agent in a git worktree under
`state/worktrees/<session>/`, like the other agent kinds.

## Slash commands

```text
/clear             start a new Pi session (new_session)
/compact [notes]   compact the conversation (compact; /compress is an alias)
/usage             non-blocking snapshot: state, model, effort, stats, commands
/model [name]      switch the model (set_model; picker without an argument)
/effort [level]    switch the thinking level (set_thinking_level;
/thinking works too)
/steer <msg>       steer the running generation
/followup <msg>    queue a follow-up message
```

`Ctrl-c` without a selection clears the queue and aborts the current turn
(`clear_queue` + `abort`); with a selection it copies, like in every chat.

## Extension UI

Pi extensions can open dialogs through the RPC sub-protocol: `select`,
`confirm`, `input` and `editor` requests arrive in the shared "Agent asks"
queue (the same keys as ACP questions), while `notify` and `setTitle` are
applied silently. Extension errors are printed in the transcript.

## Diff review and permissions

External file edits made by the agent are reviewed the same way as PTY
agents'. `ask` (default) shows them; `auto` accepts them until the process
exits or the mode is switched back. Switch with:

```text
:agent permissions [<id>] ask|auto
```

or per run with `--permissions`, or in `config.toml`:

```toml
[agents.rpc]
permissions = "ask"   # ask | auto
debug = true          # log incoming JSONL lines (<- ...) to state/agents/<id>.log
```

## Protocol and logs

The client speaks the full Pi RPC surface: `get_state`,
`get_available_models`, `get_available_thinking_levels`, `get_commands`,
`get_session_stats`, `prompt`, `steer`, `follow_up`, `clear_queue`, `abort`,
`new_session`, `compact`, `set_model`, `set_thinking_level`, `bash` and
`abort_bash`, and renders the event stream (`message_start`/`message_update`/
`message_end`, `tool_execution_*`, `compaction_*`, `auto_retry_*`,
`thinking_level_changed`, `agent_settled`).

Actions are journaled to `state/agents/<id>.jsonl` (`:agent log <id>`); with
`[agents.rpc] debug = true` the raw incoming JSONL lines are appended to
`state/agents/<id>.log`.