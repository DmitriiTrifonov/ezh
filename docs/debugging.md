# Debugging (DAP)

Go debugging works out of the box when `dlv` is on `PATH`. Set a breakpoint with `F9` or `:break`, press `F5` to start, and use the Debug panel (`Space b`) to inspect frames and variables.

## Keybindings and commands

```
F5 / Shift-F5          start or continue / stop
F9                     toggle a breakpoint on the cursor line
F10 / F11 / Shift-F11  step over / into / out
Space b                show, focus or hide the Debug panel
:debug start [program] start with another program (default: the active file's directory)
:debug over|into|out   step from the command line
:debug continue|pause|stop
:debug breakpoints     list breakpoints
:debug output          open the program output in a scratch tab
:debug eval <expr>     evaluate an expression in the current frame
:break [list|clear|add|delete] [line]
```

The panel lists frames first and the scopes of the selected frame below. `j`/`k` move, `Enter` selects a frame or expands a value, `h` collapses it, and `q` hides the panel. Breakpoints are red dots in the gutter; the paused line is marked with `▶`.

## Configuring adapters

Configure another adapter in `~/.ezh/config/config.toml`:

```toml
[debuggers.go]
command = ["dlv", "dap"]
transport = "tcp"          # stdio or tcp
request = "launch"         # launch or attach
launch = { mode = "debug", program = "${fileDir}" }

[debuggers.python]
extensions = [".py"]
command = ["python3", "-m", "debugpy.adapter"]
transport = "stdio"
launch = { program = "${file}" }
```

`${file}`, `${fileDir}` and `${workspace}` are expanded in launch and attach arguments. `debug.status`, `debug.breakpoints`, `debug.start/stop/continue/step`, `debug.stack/variables/evaluate` are exposed through the Core API and the `debug_*` MCP tools; `debug.changed` reports pauses and restarts. `EZH_DAP_REAL=1 go test ./internal/dap -run TestRealDelve` checks a real `dlv dap` when it is installed.

## Implementation notes

`internal/dap` is the DAP transport (Content-Length JSON over stdio or TCP) and `internal/server/debug.go` owns the adapter process; the core only records `core.DebugRequest` and renders state, so `stackTrace`/`scopes`/`variables`/`evaluate` never run on the core goroutine. `[debuggers.<name>]` selects an adapter by extension; Go defaults to `dlv dap` with `program = "${fileDir}"`. Start order is initialize → launch/attach → initialized → setBreakpoints → configurationDone. Breakpoints live in core, and the Debug tile and gutter are core-rendered. Tests use a fake stdio adapter.
