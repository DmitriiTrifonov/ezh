package agent

import (
	"fmt"
	"path/filepath"
	"strings"
	"sync"
)

// PresetOptions holds optional per-preset behavior flags for ACP sessions.
type PresetOptions struct {
	// ReplyNewline inserts a blank line after the user's prompt before the
	// agent's first response line so the reply always begins on a new line.
	ReplyNewline bool
}

// preset maps a short, stable agent name to the commands that launch its
// terminal UI, its ACP server, and/or its Pi-style RPC server. A preset is
// only a spelling for an explicit command: it never becomes a default, and
// arguments after the name are kept.
type preset struct {
	Command []string
	ACP     []string
	RPC     []string
	Options PresetOptions
}

var presets = map[string]preset{
	"kimi": {Command: []string{"kimi"}, ACP: []string{"kimi", "acp"}},
	// Antigravity CLI ships as `agy`; `agy acp` is its ACP stdio server.
	"antigravity": {Command: []string{"agy"}, ACP: []string{"agy", "acp"}},
	"agy":         {Command: []string{"agy"}, ACP: []string{"agy", "acp"}},
	// OpenCode's interactive TUI is `opencode`; `opencode acp` is its ACP
	// stdio server.
	"opencode": {Command: []string{"opencode"}, ACP: []string{"opencode", "acp"}},
	// Pi coding agent's interactive TUI is `pi`; `pi --mode rpc` is its
	// JSONL RPC mode over stdin/stdout.
	"pi": {Command: []string{"pi"}, RPC: []string{"pi", "--mode", "rpc"}},
}

// registeredPreset is a preset added at runtime by a plugin (ezh.preset). It
// remembers the owner so Unregister can drop it when the plugin fails to load.
type registeredPreset struct {
	preset
	owner string
}

// presetMu guards registered: plugins register from their own goroutine while
// Resolve/IsPreset may run on the server.
var (
	presetMu   sync.RWMutex
	registered = map[string]registeredPreset{}
)

// Register adds a plugin-provided preset. owner names the registering plugin so
// Unregister can drop its presets. A built-in name cannot be overridden, and
// two plugins cannot claim the same name; matching is case-insensitive.
func Register(owner, name string, command, acp []string) error {
	return RegisterWithOptions(owner, name, command, acp, PresetOptions{})
}

// RegisterWithOptions adds a plugin-provided preset with optional ACP behavior
// flags.
func RegisterWithOptions(owner, name string, command, acp []string, opts PresetOptions) error {
	key := strings.ToLower(strings.TrimSpace(name))
	if key == "" {
		return fmt.Errorf("agent preset name must not be empty")
	}
	if len(command) == 0 {
		return fmt.Errorf("agent preset %q: command must not be empty", name)
	}
	presetMu.Lock()
	defer presetMu.Unlock()
	if _, ok := presets[key]; ok {
		return fmt.Errorf("agent preset %q is built-in and cannot be overridden", name)
	}
	if _, ok := registered[key]; ok {
		return fmt.Errorf("agent preset %q is already registered", name)
	}
	registered[key] = registeredPreset{
		preset: preset{
			Command: append([]string(nil), command...),
			ACP:     append([]string(nil), acp...),
			Options: opts,
		},
		owner: owner,
	}
	return nil
}

// Unregister drops every preset registered by owner. It is used when a plugin
// fails during init so a short name it claimed does not outlive it.
func Unregister(owner string) {
	presetMu.Lock()
	for name, rp := range registered {
		if rp.owner == owner {
			delete(registered, name)
		}
	}
	presetMu.Unlock()
}

// lookup returns the preset for name, consulting the built-in table first.
// Built-in names keep priority; Register rejects them anyway, so the order only
// matters if a plugin slips one in by hand.
func lookup(name string) (preset, bool) {
	key := strings.ToLower(name)
	if p, ok := presets[key]; ok {
		return p, true
	}
	presetMu.RLock()
	rp, ok := registered[key]
	presetMu.RUnlock()
	if !ok {
		return preset{}, false
	}
	return rp.preset, true
}

// Resolve expands a known preset name into the command that starts the agent.
// Arguments after the preset name are appended, so ":agent antigravity
// --sandbox" becomes "agy --sandbox" and ":agent acp antigravity --sandbox"
// becomes "agy acp --sandbox". Unknown commands are returned unchanged.
func Resolve(command []string, acp bool) []string {
	if len(command) == 0 {
		return command
	}
	p, ok := lookup(command[0])
	if !ok {
		return command
	}
	base := p.Command
	if acp {
		if len(p.ACP) == 0 {
			return command
		}
		base = p.ACP
	}
	extra := command[1:]
	// Accept the full spelling too: `antigravity acp` and `agy acp` both mean
	// `agy acp`, not `agy acp acp`.
	if acp && len(extra) > 0 && extra[0] == "acp" {
		extra = extra[1:]
	}
	out := make([]string, 0, len(base)+len(extra))
	out = append(out, base...)
	out = append(out, extra...)
	return out
}

// ResolveRPC expands a known RPC preset name (such as `pi`) into the command
// that launches its JSONL RPC server. Arguments after the name are preserved,
// and an explicit `--mode rpc` or `--mode=rpc` is not duplicated. Unknown
// commands are returned unchanged.
func ResolveRPC(command []string) []string {
	if len(command) == 0 {
		return command
	}
	p, ok := lookup(command[0])
	if !ok || len(p.RPC) == 0 {
		return command
	}
	extra := stripModeRPC(command[1:])
	out := make([]string, 0, len(p.RPC)+len(extra))
	out = append(out, p.RPC...)
	out = append(out, extra...)
	return out
}

func stripModeRPC(args []string) []string {
	if len(args) == 0 {
		return nil
	}
	out := make([]string, 0, len(args))
	for i := 0; i < len(args); i++ {
		if args[i] == "--mode=rpc" {
			continue
		}
		if args[i] == "--mode" && i+1 < len(args) && args[i+1] == "rpc" {
			i++
			continue
		}
		out = append(out, args[i])
	}
	return out
}

// OptionsFor returns the PresetOptions for command when command[0] matches a
// registered preset.
func OptionsFor(command []string) PresetOptions {
	if len(command) == 0 {
		return PresetOptions{}
	}
	p, ok := lookup(command[0])
	if !ok {
		return PresetOptions{}
	}
	return p.Options
}

// DisplayCommand returns a copy of command with the executable reduced to its
// base name. Titles, chat headers and the action journal use it so a command
// launched through an absolute path still reads like the plain command.
func DisplayCommand(command []string) []string {
	if len(command) == 0 {
		return nil
	}
	out := make([]string, len(command))
	copy(out, command)
	out[0] = filepath.Base(out[0])
	return out
}

// IsPreset reports whether name is a known agent preset.
func IsPreset(name string) bool {
	_, ok := lookup(name)
	return ok
}
