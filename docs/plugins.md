# Plugins

Install a plugin from git into `$EZH_HOME/plugins`; its exact commit goes into `$EZH_HOME/config/plugins.lock`:

```sh
bin/ezh plugin add github.com/user/ezh-harpoon@v1.2.0
bin/ezh plugin add --yes ./local-plugin
bin/ezh plugin list
bin/ezh plugin update [name]   # prints git log and diff --stat first
bin/ezh plugin rm name         # also removes data/<name>
bin/ezh plugin sync            # match [plugins] install in config.toml
```

Without a ref the latest tag is used and `update` follows tags; with a ref the plugin stays on that tag or commit. Before installing, ezh prints the requested capabilities and asks; `--yes` skips the prompt. New capabilities on update are confirmed again, while dropping permissions needs no prompt.

## Writing a Lua plugin

A plugin is a folder with `plugin.toml` and an entry script:

```toml
name = "harpoon"
version = "0.3.0"
api = "1"
kind = "lua"
entry = "init.lua"
capabilities = ["command", "keymap", "buffer.read", "ui.notify", "data"]
```

```lua
ezh.command("harpoon-mark", function()
  local b = ezh.buffer()
  ezh.write_data("marks", b.path)
  ezh.notify("marked " .. b.name)
end)

ezh.map("n", "<F2>", "harpoon-mark")
ezh.on("buffer.saved", function(ev) ezh.notify("saved " .. ev.path) end)
```

Commands appear in Find Action and `:plugins`; `ezh.map` binds one key in normal, insert, visual or visual-line mode. The Lua API also has `ezh.buffers`, `ezh.edit`, `ezh.save`, `ezh.open`, `ezh.reveal`, `ezh.panel` for scratch panels, `ezh.task` and `ezh.read_data`/`ezh.write_data`. Every Lua call is checked against the manifest's capabilities, and Lua plugins can only write under `$EZH_HOME/data/<name>/`.

## Process plugins

Set `kind = "process"` with an executable entry for a plugin in any language. ezh starts it with `EZH_SESSION`, `EZH_SOCKET`, `EZH_PLUGIN` and `EZH_PLUGIN_DATA`, and the process talks JSON-RPC to the same Core API as agents and the TUI; its output goes to `$EZH_HOME/state/plugins/<name>.log`. A process plugin is a trusted client, not a sandbox: its capabilities are declarative, so install process plugins only from sources you trust.

## Declarative sync

Keep the list declarative and let `sync` enforce it:

```toml
[plugins]
install = ["github.com/user/ezh-harpoon@v1.2.0", "gitlab.com/x/y"]
```

## Implementation notes

`internal/plugin` installs from git and keeps exact SHAs in `Paths.Config/plugins.lock`. Lua plugins run in their own goroutine (gopher-lua; no `io`/`os`/`package`/`loadfile`), register commands and keymaps through the server's `plugin.API` adapter, and call back into core only via `Session.run/call`; capabilities are enforced per `ezh.*` call. Core records `core.PluginRequest` from `:command`/keymaps and the server drains it off the core loop. `buffer.changed`/`buffer.saved` events are version-based. Process plugins use the normal Core API, and plugins may write only under `Paths.Data/<name>`.
