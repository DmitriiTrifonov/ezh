package core

import (
	"fmt"
	"sort"
	"strings"

	"github.com/DmitriiTrifonov/ezh/internal/vim"
)

// PluginRequest is one command registered by a plugin. Like AgentRequest it
// is recorded on the core goroutine and drained by the server, because the
// plugin host must not run inside the editor loop.
type PluginRequest struct {
	Plugin  string
	Command string
	Arg     string
}

type pluginCommand struct {
	plugin string
	detail string
}

type pluginKey struct {
	plugin  string
	command string
}

// RegisterPluginCommand adds a :command backed by a plugin. Names of built-in
// commands cannot be replaced, and two plugins cannot claim the same name.
func (c *Core) RegisterPluginCommand(plugin, name, detail string) error {
	name = strings.TrimSpace(name)
	if name == "" || strings.ContainsAny(name, " \t\n") {
		return fmt.Errorf("plugin %s: invalid command name %q", plugin, name)
	}
	if isBuiltinCommand(name) || name == "plugins" {
		return fmt.Errorf("plugin %s: :%s is a built-in command", plugin, name)
	}
	if c.pluginCmds == nil {
		c.pluginCmds = make(map[string]pluginCommand)
	}
	if old, ok := c.pluginCmds[name]; ok {
		return fmt.Errorf("plugin %s: :%s is already registered by %s", plugin, name, old.plugin)
	}
	c.pluginCmds[name] = pluginCommand{plugin: plugin, detail: detail}
	return nil
}

// RegisterPluginKey binds one key in one mode ("n", "i", "v" or "V") to a
// command. The command may be built in or registered by any plugin.
func (c *Core) RegisterPluginKey(plugin, mode, key, command string) error {
	modes := map[string]bool{"n": true, "i": true, "v": true, "V": true}
	if !modes[mode] {
		return fmt.Errorf("plugin %s: mode %q must be n, i, v or V", plugin, mode)
	}
	keys := vim.Keys(key)
	if key == "" || len(keys) != 1 || keys[0] != key {
		return fmt.Errorf("plugin %s: key %q must be a single key such as <F2>", plugin, key)
	}
	command = strings.TrimSpace(command)
	if command == "" {
		return fmt.Errorf("plugin %s: empty command for key %q", plugin, key)
	}
	if c.pluginKeys == nil {
		c.pluginKeys = make(map[string]map[string]pluginKey)
	}
	if c.pluginKeys[mode] == nil {
		c.pluginKeys[mode] = make(map[string]pluginKey)
	}
	if old, ok := c.pluginKeys[mode][key]; ok {
		return fmt.Errorf("plugin %s: key %s in mode %s is already registered by %s", plugin, key, mode, old.plugin)
	}
	c.pluginKeys[mode][key] = pluginKey{plugin: plugin, command: command}
	return nil
}

// TakePluginRequest returns the pending plugin command, if any. The server
// drains it on its core loop, like :agent and :task.
func (c *Core) TakePluginRequest() (PluginRequest, bool) {
	if c.pluginReq == nil {
		return PluginRequest{}, false
	}
	req := *c.pluginReq
	c.pluginReq = nil
	return req, true
}

// pluginKey returns the command bound to key in the current mode.
func (c *Core) pluginKey(k string) (string, bool) {
	mode := ""
	switch c.km.Mode() {
	case vim.Normal:
		mode = "n"
	case vim.Insert:
		mode = "i"
	case vim.Visual:
		mode = "v"
	case vim.VisualLine:
		mode = "V"
	}
	binding, ok := c.pluginKeys[mode][k]
	return binding.command, ok
}

// pluginActions returns Find Action entries for plugin commands.
func (c *Core) pluginActions() []paletteItem {
	if len(c.pluginCmds) == 0 {
		return nil
	}
	names := make([]string, 0, len(c.pluginCmds))
	for name := range c.pluginCmds {
		names = append(names, name)
	}
	sort.Strings(names)
	out := make([]paletteItem, 0, len(names))
	for _, name := range names {
		cmd := c.pluginCmds[name]
		detail := cmd.detail
		if detail == "" {
			detail = "plugin " + cmd.plugin
		}
		out = append(out, paletteItem{label: ":" + name + " — " + detail, command: name, detail: "plugin"})
	}
	return out
}

// PluginCommandCount is the number of commands registered by plugins so far.
func (c *Core) PluginCommandCount() int { return len(c.pluginCmds) }

func (c *Core) pluginSummary() string {
	if len(c.pluginCmds) == 0 {
		return "no plugin commands (install with ezh plugin add)"
	}
	plugins := make(map[string]bool, len(c.pluginCmds))
	names := make([]string, 0, len(c.pluginCmds))
	for name, cmd := range c.pluginCmds {
		plugins[cmd.plugin] = true
		names = append(names, ":"+name)
	}
	sort.Strings(names)
	list := make([]string, 0, len(plugins))
	for name := range plugins {
		list = append(list, name)
	}
	sort.Strings(list)
	return fmt.Sprintf("plugins %s · commands %s", strings.Join(list, ", "), strings.Join(names, " "))
}

// isBuiltinCommand reports whether exec handles name before plugin commands.
func isBuiltinCommand(name string) bool {
	switch name {
	case "w", "write", "q", "quit", "qa", "qall", "wq", "x", "exit",
		"e", "edit", "tabnew", "tabe", "tabedit", "tabnext", "tabn",
		"tabprev", "tabp", "tabprevious", "tabclose", "tabc", "vsplit", "vs", "vsp",
		"only", "closewindow", "winc", "wincmd", "win", "buffers", "ls", "tabs",
		"search", "everywhere", "help", "h", "shortcuts", "quickhelp",
		"actions", "action", "problems", "hover", "definition", "goto",
		"references", "refs", "rename", "codeaction", "fix", "format", "fmt",
		"complete", "completion", "lsp", "project", "tree", "set", "buffer", "b",
		"keys", "agent", "task", "review", "changeset", "git", "detach":
		return true
	}
	return false
}

// UnregisterPlugin removes every command and key registered by plugin. It is
// used when a plugin fails during init so `:command` does not point at a
// runtime that never started.
func (c *Core) UnregisterPlugin(plugin string) {
	for name, cmd := range c.pluginCmds {
		if cmd.plugin == plugin {
			delete(c.pluginCmds, name)
		}
	}
	for mode, keys := range c.pluginKeys {
		for key, binding := range keys {
			if binding.plugin == plugin {
				delete(keys, key)
			}
		}
		if len(keys) == 0 {
			delete(c.pluginKeys, mode)
		}
	}
}
